package reconcile

import (
	"testing"
)

func newT(t *testing.T) *Ledger { return New() }

func job(t *testing.T, l *Ledger, ref string, labour, parts Money, returnable bool) {
	e := jobEntry(ref, labour, parts)
	e.PartReturnable = returnable
	mustAppend(t, l, e)
}

func find(rows []Reconciliation, ref string) *Reconciliation {
	for i := range rows {
		if NormaliseKey(rows[i].JobRef) == NormaliseKey(ref) {
			return &rows[i]
		}
	}
	return nil
}

func hasFlag(r *Reconciliation, level, substr string) bool {
	for _, f := range r.Flags {
		if f.Level == level && contains(f.Text, substr) {
			return true
		}
	}
	return false
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// A short payment leaves a shortfall that is the money to recover, not zero.
func TestShortPaid(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-1", 100000, 50000, false) // claimed 1500.00
	mustAppend(t, l, Entry{Type: ClaimSubmitted, JobRef: "WJ-1", ClaimID: "C1", SubmittedOn: MustParseDate("2026-05-15")})
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultShort,
		SettledAmount: 120000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "WJ-1")
	if r.Status != StatusShortPaid {
		t.Fatalf("status = %q, want short-paid", r.Status)
	}
	if r.Shortfall != 30000 || r.AtRisk != 30000 {
		t.Errorf("shortfall %d at-risk %d, want 30000 each", r.Shortfall, r.AtRisk)
	}
}

// A rejected claim puts the whole claimed amount at risk, never zero.
func TestRejected(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-2", 200000, 0, false)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-2", Result: ResultRejected,
		SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "WJ-2")
	if r.Status != StatusRejected || r.AtRisk != 200000 {
		t.Errorf("status %q at-risk %d, want rejected / 200000", r.Status, r.AtRisk)
	}
}

// Trap 11: an unclaimed or ageing job must surface loudly, not read as clear.
func TestUnsubmittedAndAgeingSurface(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-A", 100000, 0, false) // logged, never submitted
	job(t, l, "WJ-B", 100000, 0, false)
	mustAppend(t, l, Entry{Type: ClaimSubmitted, JobRef: "WJ-B", ClaimID: "C", SubmittedOn: MustParseDate("2026-05-01")})

	rows, summary := l.Replay(MustParseDate("2026-08-01")) // WJ-B is 92 days old, > 45
	a := find(rows, "WJ-A")
	b := find(rows, "WJ-B")
	if a.Status != StatusUnsubmitted || a.AtRisk != 100000 {
		t.Errorf("WJ-A status %q at-risk %d, want unsubmitted / 100000", a.Status, a.AtRisk)
	}
	if b.Status != StatusAgeing {
		t.Errorf("WJ-B status %q, want ageing", b.Status)
	}
	if summary.OnWorklist != 2 {
		t.Errorf("both jobs should be on the worklist, got %d", summary.OnWorklist)
	}
}

// Trap 6: a settled claim whose defective core was never returned is a silent
// liability and must be flagged as a risk.
func TestCorePending(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-3", 100000, 40000, true) // part returnable
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-3", Result: ResultSettled,
		SettledAmount: 140000, SettledOn: MustParseDate("2026-07-01")})
	rows, summary := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "WJ-3")
	if r.Status != StatusSettled {
		t.Fatalf("status %q, want settled", r.Status)
	}
	if r.PartStatus != PartPending {
		t.Fatalf("part status %q, want pending", r.PartStatus)
	}
	if !hasFlag(r, LevelRisk, "distributor is owed") {
		t.Error("a settled claim with a core not returned must raise a risk flag")
	}
	if !r.OnWorklist() {
		t.Error("a settled job with the core still owed must stay on the worklist")
	}
	if summary.CoresPending != 1 {
		t.Errorf("cores pending = %d, want 1", summary.CoresPending)
	}
}

// Once the core is dispatched and acknowledged, a fully settled job drops off
// the worklist.
func TestFullySettledDropsOff(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-4", 100000, 0, true)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-4", Result: ResultSettled,
		SettledAmount: 100000, SettledOn: MustParseDate("2026-07-01")})
	mustAppend(t, l, Entry{Type: PartDispatched, JobRef: "WJ-4", Ref: "D1", OnDate: MustParseDate("2026-07-02")})
	mustAppend(t, l, Entry{Type: PartAcknowledged, JobRef: "WJ-4", Ref: "A1", OnDate: MustParseDate("2026-07-05")})
	rows, summary := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "WJ-4")
	if r.OnWorklist() {
		t.Error("a fully settled job with its core acknowledged should be done")
	}
	if summary.OnWorklist != 0 {
		t.Errorf("worklist should be empty, got %d", summary.OnWorklist)
	}
}

// Trap: the GST credit-note deadline passed means the tax is lost — a risk.
func TestGSTDeadlinePassedAndApproaching(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-5", 100000, 0, false) // repaired 2026-05-10 -> deadline 2027-11-30
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-5", Result: ResultShort,
		SettledAmount: 60000, SettledOn: MustParseDate("2026-07-01")})

	passed, _ := l.Replay(MustParseDate("2027-12-05"))
	r := find(passed, "WJ-5")
	if !r.GST.Applies || !r.GST.Passed {
		t.Fatalf("GST should apply and be passed as of 2027-12-05: %+v", r.GST)
	}
	if !hasFlag(r, LevelRisk, "30 November") {
		t.Error("a passed GST limit must be a risk flag")
	}

	near, _ := l.Replay(MustParseDate("2027-11-01")) // 29 days before
	r = find(near, "WJ-5")
	if r.GST.Passed || r.GST.DaysLeft != 29 {
		t.Errorf("days left = %d (passed %v), want 29 not passed", r.GST.DaysLeft, r.GST.Passed)
	}
	if !hasFlag(r, LevelWarn, "near") {
		t.Error("an approaching GST limit must warn")
	}
}

// The GST rule must NOT be applied to a non-Indian job.
func TestGSTNotAppliedOutsideIndia(t *testing.T) {
	l := newT(t)
	e := jobEntry("WJ-6", 100000, 0)
	e.TaxRegime = RegimePH
	e.Currency = "PHP"
	mustAppend(t, l, e)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-6", Result: ResultShort,
		SettledAmount: 50000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2028-01-01"))
	r := find(rows, "WJ-6")
	if r.GST.Applies {
		t.Error("the Indian GST deadline must not be applied to a Philippine job")
	}
}

// A GST credit note issued but not reversed by the buyer cannot reduce tax yet.
func TestCreditNoteNotReversed(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-7", 100000, 0, false)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-7", Result: ResultShort,
		SettledAmount: 60000, SettledOn: MustParseDate("2026-07-01")})
	mustAppend(t, l, Entry{Type: CreditNote, JobRef: "WJ-7", CreditNoteNo: "CN1",
		CreditNoteDate: MustParseDate("2026-07-05"), CreditAmount: 40000, IsGST: true, BuyerReversed: false})
	rows, _ := l.Replay(MustParseDate("2026-08-01"))
	r := find(rows, "WJ-7")
	if !hasFlag(r, LevelWarn, "not reversed") {
		t.Error("an unreversed GST credit note must warn (buyer must reverse ITC since 1 Nov 2026)")
	}
}

// Overpayment is flagged as a possible duplicate, not silently accepted.
func TestOverpaid(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-8", 100000, 0, false)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-8", Result: ResultSettled,
		SettledAmount: 150000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "WJ-8")
	if r.Status != StatusOverpaid || r.Overpaid != 50000 {
		t.Errorf("status %q overpaid %d, want overpaid / 50000", r.Status, r.Overpaid)
	}
	if !hasFlag(r, LevelWarn, "duplicate") {
		t.Error("an overpayment must warn about a possible duplicate claim")
	}
}

// Trap 20: a job entered under two spellings is one job, not two, and the
// look-alike is shown beside it.
func TestOneJobTwoSpellings(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-9", 100000, 0, false)
	// A settlement typed against "wj 9" must land on the same job.
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "wj 9", Result: ResultSettled,
		SettledAmount: 100000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))
	if len(rows) != 1 {
		t.Fatalf("two spellings produced %d jobs, want 1", len(rows))
	}
	r := &rows[0]
	if r.Status != StatusSettled {
		t.Errorf("the settlement should have reconciled the job: status %q", r.Status)
	}
	if !hasFlag(r, LevelInfo, "more than one spelling") {
		t.Error("the look-alike spellings should be shown beside the job")
	}
}

// Trap 11: an event against a job that was never logged must not read as clear.
func TestSettlementWithoutJob(t *testing.T) {
	l := newT(t)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "GHOST", Result: ResultSettled,
		SettledAmount: 50000, SettledOn: MustParseDate("2026-07-01")})
	rows, summary := l.Replay(MustParseDate("2026-07-10"))
	r := find(rows, "GHOST")
	if r.Status != StatusNoJob {
		t.Errorf("status %q, want no-job", r.Status)
	}
	if !hasFlag(r, LevelRisk, "never logged") {
		t.Error("an orphan settlement must raise a risk flag")
	}
	if summary.OnWorklist != 1 {
		t.Error("the orphan must be on the worklist")
	}
}

// A job logged twice WITHOUT the Correct (supersede) path silently keeps only
// the latest figures and discards the earlier ones, understating the claim and
// the money at risk. That silent overwrite must be surfaced, not hidden.
func TestReLoggedJobSurfaces(t *testing.T) {
	l := newT(t)
	// Same reference logged twice as two independent job-logged entries (a stray
	// re-log, not a correction): first claims 5000.00, then 3000.00 by mistake.
	job(t, l, "WJ-DUP", 500000, 0, false)
	job(t, l, "WJ-DUP", 300000, 0, false)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-DUP", Result: ResultShort,
		SettledAmount: 200000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))
	if len(rows) != 1 {
		t.Fatalf("a re-logged job should still be one job, got %d", len(rows))
	}
	r := find(rows, "WJ-DUP")
	if !hasFlag(r, LevelWarn, "logged 2 times") {
		t.Errorf("a job logged twice without Correct must warn loudly; flags: %+v", r.Flags)
	}
	if !r.OnWorklist() {
		t.Error("a re-logged job must stay on the worklist to be resolved")
	}

	// A legitimate correction (supersede) must NOT trip the flag.
	l2 := newT(t)
	first := mustAppend(t, l2, jobEntry("WJ-OK", 500000, 0))
	corr := jobEntry("WJ-OK", 300000, 0)
	corr.Supersedes = &first.Index
	mustAppend(t, l2, corr)
	rows2, _ := l2.Replay(MustParseDate("2026-07-10"))
	r2 := find(rows2, "WJ-OK")
	if hasFlag(r2, LevelWarn, "logged") {
		t.Error("a proper correction (supersede) must not be flagged as a stray re-log")
	}
	if r2.Claimed != 300000 {
		t.Errorf("a correction should leave the latest figure, got claimed %d", r2.Claimed)
	}
}

// Totals are kept per currency; rupees and pesos are never added together.
func TestTotalsPerCurrency(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-IN", 100000, 0, false) // INR
	e := jobEntry("WJ-PH", 200000, 0)
	e.Currency = "PHP"
	e.TaxRegime = RegimePH
	mustAppend(t, l, e)
	_, summary := l.Replay(MustParseDate("2026-07-10"))
	if len(summary.Totals) != 2 {
		t.Fatalf("expected two currency totals, got %d", len(summary.Totals))
	}
	byCur := map[string]Money{}
	for _, tt := range summary.Totals {
		byCur[tt.Currency] = tt.Claimed
	}
	if byCur["INR"] != 100000 || byCur["PHP"] != 200000 {
		t.Errorf("per-currency claimed wrong: %+v", byCur)
	}
}

// An empty ledger summarises as nothing logged, which the UI must not render as
// "all recovered".
func TestEmptyLedger(t *testing.T) {
	l := newT(t)
	rows, summary := l.Replay(Today())
	if len(rows) != 0 || summary.Jobs != 0 || summary.OnWorklist != 0 {
		t.Errorf("empty ledger should have no jobs, got rows %d jobs %d", len(rows), summary.Jobs)
	}
}

// Multiple settlements against one claim sum to the total paid.
func TestMultipleSettlementsSum(t *testing.T) {
	l := newT(t)
	job(t, l, "WJ-10", 100000, 0, false)
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-10", Result: ResultShort,
		SettledAmount: 60000, SettledOn: MustParseDate("2026-07-01")})
	mustAppend(t, l, Entry{Type: Settlement, JobRef: "WJ-10", Result: ResultSettled,
		SettledAmount: 40000, SettledOn: MustParseDate("2026-08-01")})
	rows, _ := l.Replay(MustParseDate("2026-08-10"))
	r := find(rows, "WJ-10")
	if r.Settled != 100000 || r.Status != StatusSettled {
		t.Errorf("settled %d status %q, want 100000 / settled", r.Settled, r.Status)
	}
}
