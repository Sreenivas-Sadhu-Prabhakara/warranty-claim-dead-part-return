package reconcile

import (
	"sort"
	"strconv"
)

// This file is the whole of the reconciliation. Nothing here is stored; every
// value is computed fresh by replaying the append-only ledger, so a total can
// never drift from the events behind it, and a correction appended late gives
// exactly the same answer as one appended in order (the replay always runs in
// index order and simply skips superseded entries).

// Claim lifecycle status, derived from the claimed and settled money.
const (
	StatusUnsubmitted = "unsubmitted" // repair logged, no claim raised to the OEM yet
	StatusAwaiting    = "awaiting"    // claim raised, no settlement yet
	StatusAgeing      = "ageing"      // awaiting, and older than the chase threshold
	StatusShortPaid   = "short-paid"  // settled for less than claimed
	StatusRejected    = "rejected"    // the OEM declined the claim
	StatusOverpaid    = "overpaid"    // settled for more than claimed (check for a duplicate)
	StatusSettled     = "settled"     // paid in full
	StatusNoJob       = "no-job"      // an event exists but the job was never logged
)

// Defective-part (core/RMA) return status.
const (
	PartNotReturnable = "not-returnable"
	PartPending       = "pending"
	PartDispatchedSt  = "dispatched"
	PartAcknowledged2 = "acknowledged"
)

// Flag levels, worst first.
const (
	LevelRisk = "risk"
	LevelWarn = "warn"
	LevelInfo = "info"
)

// Flag is one issue found on a job, always carrying the rule or convention it
// rests on so the operator sees a reason, never a bare verdict.
type Flag struct {
	Level string `json:"level"`
	Text  string `json:"text"`
	Basis string `json:"basis"`
}

// GSTInfo is the credit-note deadline picture for a job, only populated where it
// applies (an Indian GST job with money unrecovered).
type GSTInfo struct {
	Applies  bool   `json:"applies"`
	Deadline Date   `json:"deadline"`
	DaysLeft int    `json:"daysLeft"`
	Passed   bool   `json:"passed"`
	Note     string `json:"note"`
}

// Reconciliation is one job, fully reconciled as of a date.
type Reconciliation struct {
	JobRef     string   `json:"jobRef"`
	Spellings  []string `json:"spellings"` // distinct raw spellings seen for this job key
	OEM        string   `json:"oem"`
	Model      string   `json:"model"`
	Serial     string   `json:"serial"`
	Defect     string   `json:"defect"`
	Currency   string   `json:"currency"`
	TaxRegime  string   `json:"taxRegime"`
	RepairedOn Date     `json:"repairedOn"`

	Labour  Money `json:"labour"`
	Parts   Money `json:"parts"`
	Claimed Money `json:"claimed"`

	ClaimID     string `json:"claimId"`
	SubmittedOn Date   `json:"submittedOn"`
	AgeDays     int    `json:"ageDays"`

	Settled   Money  `json:"settled"`
	SettledOn Date   `json:"settledOn"`
	Result    string `json:"result"`
	OEMRef    string `json:"oemRef"`
	Shortfall Money  `json:"shortfall"`
	Overpaid  Money  `json:"overpaid"`

	Status string `json:"status"`
	AtRisk Money  `json:"atRisk"`

	PartReturnable bool   `json:"partReturnable"`
	PartDesc       string `json:"partDesc"`
	PartStatus     string `json:"partStatus"`
	DispatchRef    string `json:"dispatchRef"`
	DispatchedOn   Date   `json:"dispatchedOn"`
	AckRef         string `json:"ackRef"`
	AcknowledgedOn Date   `json:"acknowledgedOn"`

	HasCreditNote  bool   `json:"hasCreditNote"`
	CreditNoteNo   string `json:"creditNoteNo"`
	CreditNoteDate Date   `json:"creditNoteDate"`
	CreditAmount   Money  `json:"creditAmount"`
	CreditIsGST    bool   `json:"creditIsGst"`
	BuyerReversed  bool   `json:"buyerReversed"`

	GST      GSTInfo `json:"gst"`
	Flags    []Flag  `json:"flags"`
	Severity int     `json:"severity"`
	OnList   bool    `json:"onWorklist"`
}

// CurrencyTotal sums money for one currency. Totals are kept per currency
// because adding rupees to pesos would be a meaningless, misleading figure.
type CurrencyTotal struct {
	Currency string `json:"currency"`
	Claimed  Money  `json:"claimed"`
	Settled  Money  `json:"settled"`
	AtRisk   Money  `json:"atRisk"`
}

// Summary is the top-of-page picture.
type Summary struct {
	Jobs           int             `json:"jobs"`
	OnWorklist     int             `json:"onWorklist"`
	Totals         []CurrencyTotal `json:"totals"`
	Counts         map[string]int  `json:"counts"`
	CoresPending   int             `json:"coresPending"`
	CoresUnacked   int             `json:"coresUnacked"`
	GSTPassed      int             `json:"gstPassed"`
	GSTApproaching int             `json:"gstApproaching"`
}

// gstApproachingDays is how near the 30 November limit a job is warned about.
const gstApproachingDays = 60

// Replay reconciles the whole ledger as of a date and returns every job,
// worst first, with a summary. asOf drives ageing and the GST deadline; pass
// Today() for the live view.
func (l *Ledger) Replay(asOf Date) ([]Reconciliation, Summary) {
	ageing := l.Params.AgeingDays
	superseded := l.supersededIndices()

	byKey := map[string]*Reconciliation{}
	var order []string
	settledSum := map[string]Money{}
	lastSettleIdx := map[string]int{}
	loggedKey := map[string]bool{}
	loggedCount := map[string]int{}

	get := func(raw string) *Reconciliation {
		key := NormaliseKey(raw)
		r := byKey[key]
		if r == nil {
			r = &Reconciliation{JobRef: raw, PartStatus: PartNotReturnable}
			byKey[key] = r
			order = append(order, key)
		}
		// Record every distinct raw spelling seen for this job (trap: one job
		// typed two ways must be shown together, not silently split).
		found := false
		for _, s := range r.Spellings {
			if s == raw {
				found = true
				break
			}
		}
		if !found {
			r.Spellings = append(r.Spellings, raw)
		}
		return r
	}

	for _, e := range l.Entries {
		if superseded[e.Index] {
			continue
		}
		r := get(e.JobRef)
		key := NormaliseKey(e.JobRef)
		switch e.Type {
		case JobLogged:
			loggedKey[key] = true
			loggedCount[key]++
			r.OEM, r.Model, r.Serial, r.Defect = e.OEM, e.Model, e.Serial, e.Defect
			r.Currency, r.TaxRegime, r.RepairedOn = e.Currency, e.TaxRegime, e.RepairedOn
			r.Labour, r.Parts = e.Labour, e.Parts
			r.PartReturnable, r.PartDesc = e.PartReturnable, e.PartDesc
			if r.PartReturnable && r.PartStatus == PartNotReturnable {
				r.PartStatus = PartPending
			}
			if !r.PartReturnable {
				r.PartStatus = PartNotReturnable
			}
			// Prefer the latest spelling as the display reference.
			r.JobRef = e.JobRef
		case ClaimSubmitted:
			r.ClaimID, r.SubmittedOn = e.ClaimID, e.SubmittedOn
		case PartDispatched:
			r.DispatchRef, r.DispatchedOn = e.Ref, e.OnDate
			if r.PartStatus != PartAcknowledged2 {
				r.PartStatus = PartDispatchedSt
			}
		case PartAcknowledged:
			r.AckRef, r.AcknowledgedOn = e.Ref, e.OnDate
			r.PartStatus = PartAcknowledged2
		case Settlement:
			settledSum[key] += e.SettledAmount
			if e.Index >= lastSettleIdx[key] {
				lastSettleIdx[key] = e.Index
				r.Result, r.SettledOn, r.OEMRef = e.Result, e.SettledOn, e.OEMRef
			}
		case CreditNote:
			r.HasCreditNote = true
			r.CreditNoteNo, r.CreditNoteDate = e.CreditNoteNo, e.CreditNoteDate
			r.CreditAmount, r.CreditIsGST, r.BuyerReversed = e.CreditAmount, e.IsGST, e.BuyerReversed
		}
	}

	out := make([]Reconciliation, 0, len(order))
	for _, key := range order {
		r := byKey[key]
		r.Settled = settledSum[key]
		finalise(r, loggedKey[key], ageing, asOf)
		reLogFlag(r, loggedCount[key])
		r.OnList = r.OnWorklist()
		out = append(out, *r)
	}

	// Worst first. Severity is the primary key, then money at risk, then age,
	// then the reference for a stable order.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		if out[i].AtRisk != out[j].AtRisk {
			return out[i].AtRisk > out[j].AtRisk
		}
		if out[i].AgeDays != out[j].AgeDays {
			return out[i].AgeDays > out[j].AgeDays
		}
		return out[i].JobRef < out[j].JobRef
	})

	return out, summarise(out)
}

// finalise computes the status, money at risk, GST picture and flags for one
// job once every entry has been applied.
func finalise(r *Reconciliation, logged bool, ageingDays int, asOf Date) {
	r.Claimed = r.Labour + r.Parts

	if !logged {
		// A settlement or part event exists but no repair was ever logged. This
		// must never read as "nothing owed": it is a hole in the records.
		r.Status = StatusNoJob
		r.AtRisk = r.Settled // whatever was paid, against an unknown claim
		r.Severity = 120
		r.Flags = append(r.Flags, Flag{LevelRisk,
			"An event was recorded for this job but the repair itself was never logged. The claimed amount is unknown, so nothing here can be called settled.",
			"records must be complete"})
		addSpellingFlag(r)
		return
	}

	rejected := r.Result == ResultRejected
	hasSettlement := !r.SettledOn.Zero() || r.Settled != 0 || r.Result != ""
	if !r.SubmittedOn.Zero() {
		r.AgeDays = DaysBetween(r.SubmittedOn, asOf)
		if r.AgeDays < 0 {
			r.AgeDays = 0
		}
	}

	switch {
	case rejected:
		r.Status = StatusRejected
		r.Shortfall = r.Claimed
		r.AtRisk = r.Claimed
		r.Severity = 100
	case !hasSettlement && r.SubmittedOn.Zero():
		r.Status = StatusUnsubmitted
		r.AtRisk = r.Claimed
		r.Severity = 50
	case !hasSettlement:
		if r.AgeDays > ageingDays {
			r.Status = StatusAgeing
			r.Severity = 60
		} else {
			r.Status = StatusAwaiting
			r.Severity = 40
		}
		r.AtRisk = r.Claimed
	case r.Settled < r.Claimed:
		r.Status = StatusShortPaid
		r.Shortfall = r.Claimed - r.Settled
		r.AtRisk = r.Shortfall
		r.Severity = 80
	case r.Settled > r.Claimed:
		r.Status = StatusOverpaid
		r.Overpaid = r.Settled - r.Claimed
		r.AtRisk = 0
		r.Severity = 20
		r.Flags = append(r.Flags, Flag{LevelWarn,
			"The OEM settled more than was claimed. Check for a duplicate claim or a settlement posted against the wrong job.",
			"reconciliation"})
	default:
		r.Status = StatusSettled
		r.AtRisk = 0
	}

	gstInfo(r, asOf)
	partFlags(r)
	creditNoteFlags(r)
	addSpellingFlag(r)
}

// gstInfo computes the GST credit-note deadline for an Indian GST job that has
// money unrecovered (short-paid or rejected), and flags a passed or near limit.
func gstInfo(r *Reconciliation, asOf Date) {
	unrecovered := r.Status == StatusShortPaid || r.Status == StatusRejected
	if r.TaxRegime != RegimeINGST || !unrecovered || r.RepairedOn.Zero() {
		return
	}
	deadline := GSTCreditNoteDeadline(r.RepairedOn)
	r.GST = GSTInfo{
		Applies:  true,
		Deadline: deadline,
		DaysLeft: DaysBetween(asOf, deadline),
		Passed:   asOf.After(deadline),
		Note: "To reduce your GST on the part you were not paid for, declare a credit note to the OEM by " +
			deadline.String() + " — 30 November after the financial year of the repair, or the date you file " +
			"the annual return if earlier (CGST s.34(2)).",
	}
	switch {
	case r.GST.Passed:
		r.Flags = append(r.Flags, Flag{LevelRisk,
			"The 30 November GST credit-note limit for this repair's financial year has passed. You can no longer reduce your GST on the unrecovered amount, so the tax on it is now a cost you bear.",
			"CGST s.34(2)"})
		if r.Severity < 90 {
			r.Severity = 90
		}
	case r.GST.DaysLeft <= gstApproachingDays:
		r.Flags = append(r.Flags, Flag{LevelWarn,
			"The GST credit-note limit for this repair is near (" + r.GST.Deadline.String() + "). Issue the credit note to the OEM before it to keep the tax recoverable.",
			"CGST s.34(2)"})
		if r.Severity < 30 {
			r.Severity += 30
		}
	}
}

// partFlags raises the dead-part liabilities the entry's problem is built
// around: a core still owed to the distributor on a paid claim, or one sent but
// never acknowledged.
func partFlags(r *Reconciliation) {
	if !r.PartReturnable {
		return
	}
	paid := r.Status == StatusSettled || r.Status == StatusShortPaid || r.Status == StatusOverpaid
	switch r.PartStatus {
	case PartPending:
		if paid {
			r.Flags = append(r.Flags, Flag{LevelRisk,
				"The claim is settled but the defective part has not been dispatched back. The distributor is owed this core and may debit you for it.",
				"OEM warranty RMA"})
			r.Severity += 70
		} else {
			r.Flags = append(r.Flags, Flag{LevelWarn,
				"The defective part still has to be returned to the distributor (core/RMA).",
				"OEM warranty RMA"})
			r.Severity += 10
		}
	case PartDispatchedSt:
		r.Flags = append(r.Flags, Flag{LevelWarn,
			"The defective part was dispatched but the distributor has not acknowledged receiving it. Keep the dispatch proof until they do.",
			"OEM warranty RMA"})
		r.Severity += 15
	}
}

// creditNoteFlags covers the GST-credit-note matching rule and the prompt to
// issue one where there is a shortfall and none yet.
func creditNoteFlags(r *Reconciliation) {
	if r.HasCreditNote && r.CreditIsGST && !r.BuyerReversed {
		r.Flags = append(r.Flags, Flag{LevelWarn,
			"You issued a GST credit note but the OEM has not reversed the matching input tax credit. Since 1 November 2026 you cannot reduce your GST until the registered buyer reverses it.",
			"CGST s.34 / s.15(3)(b), Notification 03/2026-CT"})
		if r.Severity < 35 {
			r.Severity += 35
		}
	}
	if !r.HasCreditNote && r.TaxRegime == RegimeINGST &&
		(r.Status == StatusShortPaid || r.Status == StatusRejected) && !r.GST.Passed {
		r.Flags = append(r.Flags, Flag{LevelInfo,
			"Consider issuing a GST credit note to the OEM for the unrecovered taxable value before the 30 November limit, so you do not pay GST on money you never received.",
			"CGST s.34(2)"})
	}
}

// reLogFlag surfaces a job logged more than once WITHOUT the correction
// (supersede) path. Only the latest job-logged entry's figures are counted and
// the earlier ones are silently discarded, so an accidental re-log would
// understate the claimed amount and the money at risk — exactly the silent
// erosion this tool exists to catch. A real correction supersedes the original
// and is skipped from this count, so it never trips this flag.
func reLogFlag(r *Reconciliation, logged int) {
	if logged <= 1 {
		return
	}
	r.Flags = append(r.Flags, Flag{LevelWarn,
		"This job was logged " + strconv.Itoa(logged) + " times without using Correct, so only the latest repair's figures are counted and the earlier ones are discarded — the claimed amount shown here may be wrong. If one log was meant to replace another, re-enter the change with Correct; if it is a duplicate, the figures need checking.",
		"data consistency"})
	if r.Severity < 55 {
		r.Severity = 55
	}
}

func addSpellingFlag(r *Reconciliation) {
	if len(r.Spellings) > 1 {
		list := ""
		for i, s := range r.Spellings {
			if i > 0 {
				list += ", "
			}
			list += "\"" + s + "\""
		}
		r.Flags = append(r.Flags, Flag{LevelInfo,
			"This one job was entered under more than one spelling (" + list + "). They have been treated as the same job; fix the spelling so your records read cleanly.",
			"data consistency"})
	}
}

// OnWorklist is true for a job that still needs action: not fully settled, or a
// core still owed or unacknowledged, or any risk/warn flag. A fully settled job
// with its core acknowledged and no warnings drops off the list.
func (r Reconciliation) OnWorklist() bool {
	if r.Status != StatusSettled {
		return true
	}
	if r.PartReturnable && r.PartStatus != PartAcknowledged2 {
		return true
	}
	for _, f := range r.Flags {
		if f.Level == LevelRisk || f.Level == LevelWarn {
			return true
		}
	}
	return false
}

func summarise(rows []Reconciliation) Summary {
	s := Summary{Counts: map[string]int{}}
	totals := map[string]*CurrencyTotal{}
	var currencyOrder []string
	for _, r := range rows {
		s.Jobs++
		s.Counts[r.Status]++
		if r.OnWorklist() {
			s.OnWorklist++
		}
		cur := r.Currency
		if cur == "" {
			cur = "—"
		}
		t := totals[cur]
		if t == nil {
			t = &CurrencyTotal{Currency: cur}
			totals[cur] = t
			currencyOrder = append(currencyOrder, cur)
		}
		t.Claimed += r.Claimed
		t.Settled += r.Settled
		t.AtRisk += r.AtRisk
		if r.PartReturnable && r.PartStatus == PartPending {
			s.CoresPending++
		}
		if r.PartReturnable && r.PartStatus == PartDispatchedSt {
			s.CoresUnacked++
		}
		if r.GST.Applies && r.GST.Passed {
			s.GSTPassed++
		}
		if r.GST.Applies && !r.GST.Passed && r.GST.DaysLeft <= gstApproachingDays {
			s.GSTApproaching++
		}
	}
	sort.Strings(currencyOrder)
	for _, cur := range currencyOrder {
		s.Totals = append(s.Totals, *totals[cur])
	}
	return s
}
