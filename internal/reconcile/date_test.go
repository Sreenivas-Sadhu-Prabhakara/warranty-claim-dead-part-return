package reconcile

import (
	"testing"
	"time"
)

// Trap: a wrong GST credit-note deadline makes the centre either miss the
// window (and eat the tax) or believe it has time when it does not. The
// financial-year boundary (a repair in February vs May) is where this goes
// wrong, so it is pinned here.

func TestIndianFinancialYearEnd(t *testing.T) {
	cases := map[string]string{
		"2026-05-10": "2027-03-31", // May -> FY 2026-27
		"2026-04-01": "2027-03-31", // first day of the FY
		"2026-03-31": "2026-03-31", // last day of the previous FY
		"2026-02-10": "2026-03-31", // February -> FY 2025-26
		"2027-01-01": "2027-03-31", // January still in FY 2026-27
	}
	for in, want := range cases {
		got := IndianFinancialYearEnd(MustParseDate(in))
		if got.String() != want {
			t.Errorf("IndianFinancialYearEnd(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestGSTCreditNoteDeadline(t *testing.T) {
	cases := map[string]string{
		"2026-05-10": "2027-11-30",
		"2026-02-10": "2026-11-30",
		"2026-04-01": "2027-11-30",
		"2026-03-31": "2026-11-30",
	}
	for in, want := range cases {
		got := GSTCreditNoteDeadline(MustParseDate(in))
		if got.String() != want {
			t.Errorf("GSTCreditNoteDeadline(%s) = %s, want %s", in, got, want)
		}
	}
	if !GSTCreditNoteDeadline(Date{}).Zero() {
		t.Error("the deadline of an unrecorded repair date should be the zero date")
	}
}

func TestParseDateRejectsImpossible(t *testing.T) {
	for _, in := range []string{"2026-02-30", "2027-02-29", "2026-13-01", "2026-1-1", "10/05/2026"} {
		if _, err := ParseDate(in); err == nil {
			t.Errorf("ParseDate(%q) should have been refused", in)
		}
	}
	if d, err := ParseDate(""); err != nil || !d.Zero() {
		t.Errorf("empty date should parse to the zero date, got %v err %v", d, err)
	}
}

func TestDaysBetween(t *testing.T) {
	a := NewDate(2026, time.December, 1)
	b := NewDate(2026, time.December, 31)
	if got := DaysBetween(a, b); got != 30 {
		t.Errorf("DaysBetween = %d, want 30", got)
	}
	if got := DaysBetween(b, a); got != -30 {
		t.Errorf("DaysBetween reversed = %d, want -30", got)
	}
}
