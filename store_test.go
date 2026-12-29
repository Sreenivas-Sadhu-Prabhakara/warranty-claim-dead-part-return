package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/warranty-claim-dead-part-return/internal/reconcile"
)

func TestStorePersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(reconcile.Entry{Type: reconcile.JobLogged, JobRef: "WJ-1",
		OEM: "Acme", Currency: "INR", TaxRegime: reconcile.RegimeINGST, Labour: 100000,
		RepairedOn: reconcile.MustParseDate("2026-05-10")}); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Read(func(l *reconcile.Ledger) {
		if len(l.Entries) != 1 {
			t.Fatalf("after reopen want 1 entry, got %d", len(l.Entries))
		}
		if ok, _, reason := l.Verify(); !ok {
			t.Errorf("reopened ledger did not verify: %s", reason)
		}
	})
}

// Trap 23: a damaged (empty) file must be refused, not opened as a fresh ledger
// that silently hides the loss.
func TestStoreRefusesEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Error("an empty data file should be refused, not opened empty")
	}
}

func TestStoreRefusesGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Error("an unreadable data file should be refused")
	}
}

// A failed append must leave the file untouched.
func TestStoreAppendRejectsBad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	s, _ := OpenStore(path)
	if _, err := s.Append(reconcile.Entry{Type: reconcile.JobLogged, JobRef: ""}); err == nil {
		t.Fatal("a job with no reference should be refused")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a rejected first append must not create the data file")
	}
}
