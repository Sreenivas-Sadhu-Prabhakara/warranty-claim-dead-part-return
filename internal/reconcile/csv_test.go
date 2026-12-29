package reconcile

import (
	"encoding/csv"
	"strings"
	"testing"
)

func TestWorklistCSV(t *testing.T) {
	l := New()
	job := jobEntry("WJ-1", 100000, 50000)
	l.Append(job)
	l.Append(Entry{Type: Settlement, JobRef: "WJ-1", Result: ResultShort,
		SettledAmount: 120000, SettledOn: MustParseDate("2026-07-01")})
	rows, _ := l.Replay(MustParseDate("2026-07-10"))

	var b strings.Builder
	if err := WriteWorklistCSV(&b, rows); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("want header + one row, got %d", len(records))
	}
	if records[0][0] != "job_ref" {
		t.Errorf("first column header = %q", records[0][0])
	}
	// shortfall column must read 300.00 (claimed 1500 - settled 1200)
	header := records[0]
	col := map[string]int{}
	for i, h := range header {
		col[h] = i
	}
	if records[1][col["shortfall"]] != "300.00" {
		t.Errorf("shortfall = %q, want 300.00", records[1][col["shortfall"]])
	}
	if records[1][col["status"]] != StatusShortPaid {
		t.Errorf("status = %q", records[1][col["status"]])
	}
}

func TestLedgerCSV(t *testing.T) {
	l := New()
	l.Append(jobEntry("WJ-1", 100000, 0))
	var b strings.Builder
	if err := WriteLedgerCSV(&b, l.Entries); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "job-logged") {
		t.Error("ledger CSV should name the entry type")
	}
	if !strings.Contains(b.String(), l.Entries[0].Hash) {
		t.Error("ledger CSV should carry the hash so the chain can be checked externally")
	}
}
