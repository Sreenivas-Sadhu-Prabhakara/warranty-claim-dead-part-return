package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// HashVersionV1 tags the canonical form each entry is hashed under. It is part
// of the hashed bytes, so if a later version of the tool adds a field the old
// entries keep hashing under v1 and an existing ledger still verifies. Never
// change what canonicalV1 covers; add a canonicalV2 instead.
const HashVersionV1 = "warranty-entry-v1"

// Entry is one event in the life of a warranty claim. Every field a claim could
// carry lives here; which ones matter depends on Type. An entry is written once
// and never altered — a mistake is fixed by appending a correction that
// supersedes it, so the original stays visible and the history is honest.
//
// The money-governing facts of a job — what was claimed, in which currency, on
// what repair date, under which tax regime — are all inside the job-logged
// entry and are therefore inside its hash. They cannot be relaxed later to make
// a past shortfall read clean: a new figure means a new, visible correction.
type Entry struct {
	Index      int       `json:"index"`
	Type       EntryType `json:"type"`
	RecordedAt time.Time `json:"recordedAt"`
	Supersedes *int      `json:"supersedes,omitempty"`
	JobRef     string    `json:"jobRef"`
	Note       string    `json:"note,omitempty"`

	// job-logged
	OEM            string `json:"oem,omitempty"`
	Model          string `json:"model,omitempty"`
	Serial         string `json:"serial,omitempty"`
	Defect         string `json:"defect,omitempty"`
	RepairedOn     Date   `json:"repairedOn"`
	Currency       string `json:"currency,omitempty"`
	TaxRegime      string `json:"taxRegime,omitempty"`
	Labour         Money  `json:"labour"`
	Parts          Money  `json:"parts"`
	PartReturnable bool   `json:"partReturnable,omitempty"`
	PartDesc       string `json:"partDesc,omitempty"`

	// claim-submitted
	ClaimID     string `json:"claimId,omitempty"`
	SubmittedOn Date   `json:"submittedOn"`

	// part-dispatched / part-acknowledged
	Ref    string `json:"ref,omitempty"` // dispatch reference or distributor's acknowledgement
	OnDate Date   `json:"onDate"`        // dispatch date or acknowledgement date

	// settlement
	Result        string `json:"result,omitempty"`
	SettledAmount Money  `json:"settledAmount"`
	SettledOn     Date   `json:"settledOn"`
	OEMRef        string `json:"oemRef,omitempty"` // the OEM's own settlement/claim reference

	// credit-note (the centre's own, issued against a shortfall)
	CreditNoteNo   string `json:"creditNoteNo,omitempty"`
	CreditNoteDate Date   `json:"creditNoteDate"`
	CreditAmount   Money  `json:"creditAmount"`
	IsGST          bool   `json:"isGst,omitempty"`
	BuyerReversed  bool   `json:"buyerReversed,omitempty"`

	HashVersion string `json:"hashVersion"`
	PrevHash    string `json:"prevHash"`
	Hash        string `json:"hash"`
}

// canonicalV1 is the exact, ordered projection of an entry that gets hashed. It
// omits Hash (the thing being computed) and nothing else of substance. Adding a
// field to Entry does not change this struct, so v1 hashes stay stable.
type canonicalV1 struct {
	Version        string    `json:"v"`
	Index          int       `json:"index"`
	Type           EntryType `json:"type"`
	RecordedAt     string    `json:"recordedAt"`
	Supersedes     *int      `json:"supersedes"`
	JobRef         string    `json:"jobRef"`
	Note           string    `json:"note"`
	OEM            string    `json:"oem"`
	Model          string    `json:"model"`
	Serial         string    `json:"serial"`
	Defect         string    `json:"defect"`
	RepairedOn     string    `json:"repairedOn"`
	Currency       string    `json:"currency"`
	TaxRegime      string    `json:"taxRegime"`
	Labour         Money     `json:"labour"`
	Parts          Money     `json:"parts"`
	PartReturnable bool      `json:"partReturnable"`
	PartDesc       string    `json:"partDesc"`
	ClaimID        string    `json:"claimId"`
	SubmittedOn    string    `json:"submittedOn"`
	Ref            string    `json:"ref"`
	OnDate         string    `json:"onDate"`
	Result         string    `json:"result"`
	SettledAmount  Money     `json:"settledAmount"`
	SettledOn      string    `json:"settledOn"`
	OEMRef         string    `json:"oemRef"`
	CreditNoteNo   string    `json:"creditNoteNo"`
	CreditNoteDate string    `json:"creditNoteDate"`
	CreditAmount   Money     `json:"creditAmount"`
	IsGST          bool      `json:"isGst"`
	BuyerReversed  bool      `json:"buyerReversed"`
	PrevHash       string    `json:"prevHash"`
}

// hashWith computes the entry's hash given the previous entry's hash. It is a
// pure function of the entry's content and the chain so far.
func (e Entry) hashWith(prevHash string) string {
	c := canonicalV1{
		Version: HashVersionV1, Index: e.Index, Type: e.Type,
		RecordedAt: e.RecordedAt.UTC().Format(time.RFC3339Nano), Supersedes: e.Supersedes,
		JobRef: e.JobRef, Note: e.Note, OEM: e.OEM, Model: e.Model, Serial: e.Serial,
		Defect: e.Defect, RepairedOn: e.RepairedOn.String(), Currency: e.Currency,
		TaxRegime: e.TaxRegime, Labour: e.Labour, Parts: e.Parts,
		PartReturnable: e.PartReturnable, PartDesc: e.PartDesc, ClaimID: e.ClaimID,
		SubmittedOn: e.SubmittedOn.String(), Ref: e.Ref, OnDate: e.OnDate.String(),
		Result: e.Result, SettledAmount: e.SettledAmount, SettledOn: e.SettledOn.String(),
		OEMRef: e.OEMRef, CreditNoteNo: e.CreditNoteNo, CreditNoteDate: e.CreditNoteDate.String(),
		CreditAmount: e.CreditAmount, IsGST: e.IsGST, BuyerReversed: e.BuyerReversed,
		PrevHash: prevHash,
	}
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Ledger is the whole data file: who it belongs to, the settings, and the
// append-only list of entries. Nothing derived is stored — every balance and
// status is computed by replaying the entries, so a stored total can never
// drift from the events behind it.
type Ledger struct {
	Business Business `json:"business"`
	Params   Params   `json:"params"`
	Entries  []Entry  `json:"entries"`
}

// New returns an empty ledger with default settings.
func New() *Ledger {
	return &Ledger{Params: DefaultParams(), Entries: []Entry{}}
}

// Normalise repairs an older or partial settings block after a load. It does
// NOT touch entries or recompute hashes: the entries are what was signed, and
// changing them would be exactly the tampering the chain exists to catch.
func (l *Ledger) Normalise() {
	l.Params.Normalise()
	if l.Entries == nil {
		l.Entries = []Entry{}
	}
}

// supersededIndices returns the set of entry indices that some later entry
// corrects. A superseded entry stays in the log but is left out of the replay.
func (l *Ledger) supersededIndices() map[int]bool {
	set := map[int]bool{}
	for _, e := range l.Entries {
		if e.Supersedes != nil {
			set[*e.Supersedes] = true
		}
	}
	return set
}

// Append validates an entry, chains it onto the ledger and returns the stored
// copy with its index, hash and recorded time filled in. The entry is hashed
// against the current tail, so the order entries are appended in is fixed into
// the chain.
func (l *Ledger) Append(e Entry) (Entry, error) {
	if err := l.validate(e); err != nil {
		return Entry{}, err
	}
	e.Index = len(l.Entries)
	if e.RecordedAt.IsZero() {
		e.RecordedAt = time.Now()
	}
	e.HashVersion = HashVersionV1
	e.PrevHash = ""
	if len(l.Entries) > 0 {
		e.PrevHash = l.Entries[len(l.Entries)-1].Hash
	}
	e.Hash = e.hashWith(e.PrevHash)
	l.Entries = append(l.Entries, e)
	return e, nil
}

// validate checks an entry before it is appended. It is deliberately strict:
// bad input stopped here never reaches the chain.
func (l *Ledger) validate(e Entry) error {
	if !IsEntryType(e.Type) {
		return fmt.Errorf("%q is not an event this tool records", e.Type)
	}
	if strings.TrimSpace(e.JobRef) == "" {
		return fmt.Errorf("every entry must name a job")
	}
	if e.Supersedes != nil {
		idx := *e.Supersedes
		if idx < 0 || idx >= len(l.Entries) {
			return fmt.Errorf("there is no entry %d to correct", idx)
		}
		target := l.Entries[idx]
		if target.Type != e.Type {
			return fmt.Errorf("a %s correction cannot supersede a %s entry", e.Type, target.Type)
		}
		if NormaliseKey(target.JobRef) != NormaliseKey(e.JobRef) {
			return fmt.Errorf("a correction must be for the same job as the entry it supersedes")
		}
		if l.supersededIndices()[idx] {
			return fmt.Errorf("entry %d has already been corrected; correct the current version instead", idx)
		}
	}
	switch e.Type {
	case JobLogged:
		if e.Labour < 0 || e.Parts < 0 {
			return fmt.Errorf("a claimed amount cannot be negative")
		}
		if e.Labour == 0 && e.Parts == 0 {
			return fmt.Errorf("a job must claim some labour or part amount")
		}
		if e.Currency == "" {
			return fmt.Errorf("a job needs a currency")
		}
		if !validRegime(e.TaxRegime) {
			return fmt.Errorf("%q is not a tax regime: use IN-GST, PH or other", e.TaxRegime)
		}
		if e.RepairedOn.Zero() {
			return fmt.Errorf("a job needs the repair date")
		}
	case Settlement:
		if !validResult(e.Result) {
			return fmt.Errorf("a settlement result must be settled, short or rejected")
		}
		if e.Result == ResultRejected && e.SettledAmount != 0 {
			return fmt.Errorf("a rejected claim pays nothing: its settled amount must be zero")
		}
		if e.SettledAmount < 0 {
			return fmt.Errorf("a settled amount cannot be negative")
		}
	case CreditNote:
		if e.CreditAmount <= 0 {
			return fmt.Errorf("a credit note needs an amount")
		}
	}
	return nil
}

// Verify re-walks the chain and reports the first entry whose stored hash does
// not match its content, or whose link to the previous entry is broken. ok is
// true only when every entry hashes exactly as stored. This is the operation
// that turns a quietly altered settled amount from an invisible loss into a
// named, located failure.
func (l *Ledger) Verify() (ok bool, brokenAt int, reason string) {
	prev := ""
	for i, e := range l.Entries {
		if e.Index != i {
			return false, i, fmt.Sprintf("entry %d is stored out of order (it carries index %d)", i, e.Index)
		}
		if e.PrevHash != prev {
			return false, i, fmt.Sprintf("entry %d does not link to the one before it; the chain was cut or reordered here", i)
		}
		if want := e.hashWith(prev); want != e.Hash {
			return false, i, fmt.Sprintf("entry %d has been changed since it was recorded (its content no longer matches its hash)", i)
		}
		prev = e.Hash
	}
	return true, -1, ""
}

// NormaliseKey folds a reference down to a match key: lower case, with spaces
// and punctuation removed. "WJ-001", "wj 001" and "wj001" are one job, so a
// claim cannot be recorded against two spellings of the same reference and then
// read back as two separate, each-looks-settled claims.
func NormaliseKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
