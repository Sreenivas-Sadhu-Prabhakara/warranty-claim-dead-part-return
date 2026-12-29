package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/warranty-claim-dead-part-return/internal/reconcile"
)

// Store keeps the warranty ledger in memory and on disk in one plain JSON file.
//
// There is no database and no server. The file sits wherever the operator
// points -data at. Writes go to a temporary file in the same directory and are
// then renamed over the old one, so a crash, a full disk or a closed laptop
// leaves the previous good file intact rather than half of a new one. Memory is
// only ever changed after the file is safely saved.
type Store struct {
	mu     sync.RWMutex
	path   string
	ledger *reconcile.Ledger
}

// OpenStore loads the data file, or starts an empty ledger if there is not one
// yet. It does not create the file until something is saved, so running the
// tool to look at it leaves nothing behind. A file that exists but is empty or
// unreadable is refused loudly rather than opened as a fresh ledger — opening
// it empty would hide the loss.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, ledger: reconcile.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start a new ledger", absolute)
	}
	loaded := reconcile.New()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	loaded.Normalise()
	s.ledger = loaded
	return s, nil
}

// Path is where the data file lives, printed at startup and shown in the
// interface so the operator always knows which file they are editing.
func (s *Store) Path() string { return s.path }

// Read runs fn against the ledger under a read lock. fn must not keep the
// pointer or change anything behind it.
func (s *Store) Read(fn func(l *reconcile.Ledger)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.ledger)
}

// Append adds one entry to the append-only log and saves. The entry is
// validated and chained inside Ledger.Append; if that or the save fails, memory
// and disk both still hold what they held before. Returns the stored entry.
func (s *Store) Append(e reconcile.Entry) (reconcile.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := s.copy()
	if err != nil {
		return reconcile.Entry{}, err
	}
	saved, err := next.Append(e)
	if err != nil {
		return reconcile.Entry{}, err
	}
	if err := s.save(next); err != nil {
		return reconcile.Entry{}, err
	}
	s.ledger = next
	return saved, nil
}

// SaveSettings replaces the live settings (who the ledger belongs to and the
// ageing threshold). These are not part of the hashed, append-only log: they
// are operating preferences, and changing the ageing threshold re-judges which
// claims are "ageing" without touching any money a claim is owed.
func (s *Store) SaveSettings(business reconcile.Business, params reconcile.Params) error {
	if err := params.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := s.copy()
	if err != nil {
		return err
	}
	next.Business = business
	next.Params = params
	if err := s.save(next); err != nil {
		return err
	}
	s.ledger = next
	return nil
}

// copy returns a deep copy of the current ledger via a JSON round-trip, so a
// failed mutation cannot leave the live ledger half-changed.
func (s *Store) copy() (*reconcile.Ledger, error) {
	raw, err := json.Marshal(s.ledger)
	if err != nil {
		return nil, fmt.Errorf("could not copy the ledger: %w", err)
	}
	next := reconcile.New()
	if err := json.Unmarshal(raw, next); err != nil {
		return nil, fmt.Errorf("could not copy the ledger: %w", err)
	}
	next.Normalise()
	return next, nil
}

// save writes the data file atomically: a temporary file in the same directory,
// flushed to disk, then renamed over the target.
func (s *Store) save(ledger *reconcile.Ledger) error {
	raw, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the ledger: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// The ledger holds a service centre's claims and money. It is readable by
	// its owner and nobody else.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
