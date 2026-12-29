package reconcile

import (
	"encoding/json"
	"testing"
)

func jobEntry(ref string, labour, parts Money) Entry {
	return Entry{Type: JobLogged, JobRef: ref, OEM: "Acme", Model: "AC-1", Currency: "INR",
		TaxRegime: RegimeINGST, Labour: labour, Parts: parts, RepairedOn: MustParseDate("2026-05-10")}
}

func mustAppend(t *testing.T, l *Ledger, e Entry) Entry {
	t.Helper()
	saved, err := l.Append(e)
	if err != nil {
		t.Fatalf("append %s: %v", e.Type, err)
	}
	return saved
}

// Trap: a quietly altered settled amount turns a short-pay into an apparent
// full settlement, and the lost cash becomes invisible. The hash chain must
// catch exactly that, and name where.
func TestVerifyDetectsMutation(t *testing.T) {
	l := New()
	mustAppend(t, l, jobEntry("WJ-1", 100000, 50000))
	mustAppend(t, l, jobEntry("WJ-2", 200000, 0))
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-2", Result: ResultShort,
		SettledAmount: 120000, SettledOn: MustParseDate("2026-07-01")})

	if ok, _, _ := l.Verify(); !ok {
		t.Fatal("a freshly built ledger should verify")
	}

	// Someone edits the settled amount up to the full claim, in place.
	l.Entries[2].SettledAmount = 200000
	ok, at, reason := l.Verify()
	if ok {
		t.Fatal("verify should have caught the altered settled amount")
	}
	if at != 2 {
		t.Errorf("break reported at %d, want 2", at)
	}
	if reason == "" {
		t.Error("a broken chain must come with a reason")
	}
}

// A mutation that survives a save/load round trip must still be caught.
func TestVerifyAfterRoundTrip(t *testing.T) {
	l := New()
	mustAppend(t, l, jobEntry("WJ-1", 100000, 0))
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultSettled,
		SettledAmount: 100000, SettledOn: MustParseDate("2026-07-01")})

	raw, _ := json.Marshal(l)
	// Tamper with the serialised bytes: flip the settled amount.
	var reload Ledger
	if err := json.Unmarshal(raw, &reload); err != nil {
		t.Fatal(err)
	}
	reload.Entries[1].SettledAmount = 1
	if ok, _, _ := reload.Verify(); ok {
		t.Fatal("verify should fail after the serialised amount was changed")
	}
}

// The hash version is part of the hashed bytes (trap 13): two entries with the
// same content hash deterministically, and the hash depends on the chain.
func TestHashIsDeterministicAndChained(t *testing.T) {
	a := jobEntry("WJ-1", 100000, 0)
	a.Index = 0
	h1 := a.hashWith("")
	h2 := a.hashWith("")
	if h1 != h2 {
		t.Error("the same entry must hash the same way twice")
	}
	if a.hashWith("prev-x") == h1 {
		t.Error("the hash must depend on the previous hash")
	}
}

// Trap 16: a correction appended late must give the same final state as one
// appended in order. Here a job's claim is corrected; whether the correction is
// entry 1 or entry 3, the live claimed amount must be the same.
func TestReplayOrderIndependence(t *testing.T) {
	// In order: log, correct the log, then settle.
	a := New()
	first := mustAppend(t, a, jobEntry("WJ-1", 100000, 0))
	corr := jobEntry("WJ-1", 80000, 0)
	corr.Supersedes = &first.Index
	mustAppend(t, a, corr)
	mustAppend(t, a, Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultSettled,
		SettledAmount: 80000, SettledOn: MustParseDate("2026-07-01")})

	// Out of order: log, settle, THEN correct the log afterwards.
	b := New()
	first2 := mustAppend(t, b, jobEntry("WJ-1", 100000, 0))
	mustAppend(t, b, Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultSettled,
		SettledAmount: 80000, SettledOn: MustParseDate("2026-07-01")})
	corr2 := jobEntry("WJ-1", 80000, 0)
	corr2.Supersedes = &first2.Index
	mustAppend(t, b, corr2)

	asOf := MustParseDate("2026-08-01")
	ra, _ := a.Replay(asOf)
	rb, _ := b.Replay(asOf)
	if len(ra) != 1 || len(rb) != 1 {
		t.Fatalf("expected one job each, got %d and %d", len(ra), len(rb))
	}
	if ra[0].Claimed != rb[0].Claimed || ra[0].Claimed != 80000 {
		t.Errorf("claimed differs by order: in-order %d, late %d (want 80000)", ra[0].Claimed, rb[0].Claimed)
	}
	if ra[0].Status != rb[0].Status || ra[0].Status != StatusSettled {
		t.Errorf("status differs by order: %q vs %q", ra[0].Status, rb[0].Status)
	}
}

func TestCorrectionGuards(t *testing.T) {
	l := New()
	first := mustAppend(t, l, jobEntry("WJ-1", 100000, 0))

	// Cannot supersede with a different type.
	bad := Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultSettled, SettledAmount: 1, Supersedes: &first.Index}
	if _, err := l.Append(bad); err == nil {
		t.Error("a settlement must not be able to supersede a job entry")
	}

	// Cannot correct an already-corrected entry; must correct the current head.
	corr := jobEntry("WJ-1", 90000, 0)
	corr.Supersedes = &first.Index
	mustAppend(t, l, corr)
	stale := jobEntry("WJ-1", 70000, 0)
	stale.Supersedes = &first.Index
	if _, err := l.Append(stale); err == nil {
		t.Error("correcting an already-superseded entry must be refused")
	}
}

func TestAppendValidation(t *testing.T) {
	l := New()
	bad := []Entry{
		{Type: JobLogged, JobRef: ""},   // no job ref
		{Type: "nonsense", JobRef: "x"}, // unknown type
		{Type: JobLogged, JobRef: "x", Currency: "INR", TaxRegime: RegimeINGST, RepairedOn: MustParseDate("2026-05-10")}, // zero amounts
		{Type: Settlement, JobRef: "x", Result: ResultRejected, SettledAmount: 5},                                        // rejected but paid
		{Type: Settlement, JobRef: "x", Result: "maybe"},                                                                 // bad result
	}
	for i, e := range bad {
		if _, err := l.Append(e); err == nil {
			t.Errorf("bad entry %d should have been refused", i)
		}
	}
}
