package reconcile

import "fmt"

// Entry type names. Every event that happens to a warranty claim is one of
// these, appended to the ledger and never changed in place.
type EntryType string

const (
	JobLogged        EntryType = "job-logged"        // a warranty repair, with what is being claimed
	ClaimSubmitted   EntryType = "claim-submitted"   // the claim raised to the OEM, with its claim id
	PartDispatched   EntryType = "part-dispatched"   // the defective part sent back (core/RMA)
	PartAcknowledged EntryType = "part-acknowledged" // the distributor confirmed receiving it
	Settlement       EntryType = "settlement"        // the OEM settled, short-paid or rejected the claim
	CreditNote       EntryType = "credit-note"       // a credit note the centre issued against a shortfall
)

// IsEntryType reports whether t is one this tool knows. An unknown type from a
// hand-edited file is refused loudly rather than silently ignored.
func IsEntryType(t EntryType) bool {
	switch t {
	case JobLogged, ClaimSubmitted, PartDispatched, PartAcknowledged, Settlement, CreditNote:
		return true
	}
	return false
}

// Settlement results.
const (
	ResultSettled  = "settled"  // paid in full against the claim
	ResultShort    = "short"    // paid less than claimed
	ResultRejected = "rejected" // the OEM declined the claim
)

func validResult(r string) bool {
	return r == ResultSettled || r == ResultShort || r == ResultRejected
}

// Tax regimes. The GST credit-note deadline is specific to India and is only
// computed for IN-GST jobs; for the Philippines and elsewhere the tool says so
// rather than applying a rule it has not checked.
const (
	RegimeINGST = "IN-GST"
	RegimePH    = "PH"
	RegimeOther = "other"
)

func validRegime(r string) bool {
	return r == RegimeINGST || r == RegimePH || r == RegimeOther
}

// Business is who the ledger belongs to. The GSTIN is optional and is never put
// in a log line or an export filename.
type Business struct {
	Name     string `json:"name"`
	GSTIN    string `json:"gstin"`
	Locality string `json:"locality"`
}

// Params are the figures the operator can set. None of them is a statutory rate
// this tool invents: the one hard legal date it uses (the 30 November GST
// credit-note limit) is computed from the repair date and section 34, not kept
// here. AgeingDays is this tool's own convention for when an unanswered claim
// should move onto the chase list, not a figure any OEM publishes.
type Params struct {
	// AgeingDays: a submitted claim with no settlement older than this many days
	// is flagged "ageing". Warranty reimbursement cycles vary by OEM; this is a
	// starting point, editable.
	AgeingDays int `json:"ageingDays"`
	// DefaultCurrency and DefaultTaxRegime seed a new job's form only.
	DefaultCurrency  string `json:"defaultCurrency"`
	DefaultTaxRegime string `json:"defaultTaxRegime"`
}

// DefaultAgeingDays is the shipped convention for the chase threshold.
const DefaultAgeingDays = 45

// DefaultParams are the starting settings for a new ledger.
func DefaultParams() Params {
	return Params{
		AgeingDays:       DefaultAgeingDays,
		DefaultCurrency:  "INR",
		DefaultTaxRegime: RegimeINGST,
	}
}

// Validate refuses settings that would make the reconciliation meaningless.
func (p Params) Validate() error {
	if p.AgeingDays < 0 || p.AgeingDays > 3650 {
		return fmt.Errorf("the ageing threshold of %d days is not a sensible number of days", p.AgeingDays)
	}
	if p.DefaultCurrency == "" {
		return fmt.Errorf("a default currency is needed")
	}
	if !validRegime(p.DefaultTaxRegime) {
		return fmt.Errorf("%q is not a tax regime: use IN-GST, PH or other", p.DefaultTaxRegime)
	}
	return nil
}

// Normalise fills blanks on a ledger loaded from disk so an older or truncated
// settings block does not leave the tool in an unusable state.
func (p *Params) Normalise() {
	if p.AgeingDays <= 0 {
		p.AgeingDays = DefaultAgeingDays
	}
	if p.DefaultCurrency == "" {
		p.DefaultCurrency = "INR"
	}
	if !validRegime(p.DefaultTaxRegime) {
		p.DefaultTaxRegime = RegimeINGST
	}
}
