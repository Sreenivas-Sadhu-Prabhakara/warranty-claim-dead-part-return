package reconcile

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// The two exports below use THIS TOOL'S OWN column layout. Neither is a
// prescribed statutory form or an OEM claim-portal format: they are a plain
// spreadsheet of what the tool holds, for the operator's own working and
// backup. Check any figure against the OEM's own portal before acting on it.

// WriteWorklistCSV writes the reconciled jobs, worst first, as a spreadsheet.
func WriteWorklistCSV(w io.Writer, rows []Reconciliation) error {
	cw := csv.NewWriter(w)
	header := []string{
		"job_ref", "oem", "model", "serial", "currency", "status",
		"claimed", "settled", "shortfall", "at_risk",
		"claim_id", "submitted_on", "age_days", "result", "settled_on",
		"part_status", "dispatch_ref", "ack_ref",
		"credit_note_no", "credit_is_gst", "buyer_reversed",
		"gst_deadline", "gst_days_left", "gst_deadline_passed",
		"issues",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range rows {
		var issues []string
		for _, f := range r.Flags {
			issues = append(issues, f.Text)
		}
		gstDeadline, gstDays, gstPassed := "", "", ""
		if r.GST.Applies {
			gstDeadline = r.GST.Deadline.String()
			gstDays = fmt.Sprintf("%d", r.GST.DaysLeft)
			gstPassed = yesNo(r.GST.Passed)
		}
		rec := []string{
			r.JobRef, r.OEM, r.Model, r.Serial, r.Currency, r.Status,
			FormatMoney(r.Claimed), FormatMoney(r.Settled), FormatMoney(r.Shortfall), FormatMoney(r.AtRisk),
			r.ClaimID, r.SubmittedOn.String(), fmt.Sprintf("%d", r.AgeDays), r.Result, r.SettledOn.String(),
			r.PartStatus, r.DispatchRef, r.AckRef,
			r.CreditNoteNo, yesNo(r.CreditIsGST), yesNo(r.BuyerReversed),
			gstDeadline, gstDays, gstPassed,
			strings.Join(issues, " | "),
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteLedgerCSV writes the raw append-only log, one row per entry, including
// the hash chain, so the whole history can be archived or independently checked.
func WriteLedgerCSV(w io.Writer, entries []Entry) error {
	cw := csv.NewWriter(w)
	header := []string{
		"index", "type", "recorded_at", "supersedes", "job_ref",
		"detail", "amount", "currency", "date", "note", "hash",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, e := range entries {
		sup := ""
		if e.Supersedes != nil {
			sup = fmt.Sprintf("%d", *e.Supersedes)
		}
		detail, amount, date := entrySummary(e)
		rec := []string{
			fmt.Sprintf("%d", e.Index), string(e.Type), e.RecordedAt.Format("2006-01-02T15:04:05Z07:00"),
			sup, e.JobRef, detail, amount, e.Currency, date, e.Note, e.Hash,
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// entrySummary renders the type-specific payload of an entry for the ledger CSV.
func entrySummary(e Entry) (detail, amount, date string) {
	switch e.Type {
	case JobLogged:
		return fmt.Sprintf("%s %s (%s)", e.OEM, e.Model, e.TaxRegime),
			FormatMoney(e.Labour + e.Parts), e.RepairedOn.String()
	case ClaimSubmitted:
		return "claim " + e.ClaimID, "", e.SubmittedOn.String()
	case PartDispatched:
		return "dispatched " + e.Ref, "", e.OnDate.String()
	case PartAcknowledged:
		return "acknowledged " + e.Ref, "", e.OnDate.String()
	case Settlement:
		return "result " + e.Result + " (OEM ref " + e.OEMRef + ")", FormatMoney(e.SettledAmount), e.SettledOn.String()
	case CreditNote:
		g := ""
		if e.IsGST {
			g = " GST"
		}
		return "credit note" + g + " " + e.CreditNoteNo, FormatMoney(e.CreditAmount), e.CreditNoteDate.String()
	}
	return "", "", ""
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
