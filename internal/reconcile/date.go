package reconcile

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day with no time and no zone. Every date in this tool is a
// day printed on a document — a repair date, a claim submission, a credit-note
// date — and a clock or a zone has no business anywhere near it. Comparing two
// time.Time values parsed in different zones is the classic way to land a day
// out on a statutory deadline, so the type carries only the three numbers.
type Date struct {
	Year  int        `json:"year"`
	Month time.Month `json:"month"`
	Day   int        `json:"day"`
}

// ISO is the only format read or written: YYYY-MM-DD, which is what an
// <input type="date"> sends and what a spreadsheet sorts correctly.
const ISO = "2006-01-02"

// NewDate normalises as it builds. ParseDate is the stricter door for input.
func NewDate(year int, month time.Month, day int) Date {
	return fromTime(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

func fromTime(t time.Time) Date {
	return Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}
}

// Time is the midnight-UTC instant of the day, used only as the engine for date
// arithmetic. It never escapes this package as a time.
func (d Date) Time() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// Zero reports whether the date was never set. "Not recorded" is a meaningful
// state: a claim whose submission date nobody typed cannot be aged.
func (d Date) Zero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return d.Time().Format(ISO)
}

func (d Date) Before(o Date) bool { return d.Time().Before(o.Time()) }
func (d Date) After(o Date) bool  { return d.Time().After(o.Time()) }
func (d Date) Equal(o Date) bool  { return d == o }

// ParseDate reads YYYY-MM-DD and rejects a day that does not exist in its month,
// so 2026-02-30 is an error rather than quietly becoming March. An empty string
// parses to the zero date without complaint.
func ParseDate(raw string) (Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Date{}, nil
	}
	t, err := time.ParseInLocation(ISO, raw, time.UTC)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date in YYYY-MM-DD form", raw)
	}
	if t.Format(ISO) != raw {
		return Date{}, fmt.Errorf("%q is not a real date", raw)
	}
	return fromTime(t), nil
}

// MustParseDate is for tests and literals in this repository, where a bad date
// is a bug rather than bad input.
func MustParseDate(raw string) Date {
	d, err := ParseDate(raw)
	if err != nil {
		panic(err)
	}
	return d
}

// MarshalJSON writes the ISO string the UI expects, and the zero date as "".
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON accepts the ISO string, and an older {year,month,day} object.
func (d *Date) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		parsed, err := ParseDate(s)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	}
	var shape struct {
		Year  int        `json:"year"`
		Month time.Month `json:"month"`
		Day   int        `json:"day"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fmt.Errorf("could not read a date from %s", string(raw))
	}
	if shape.Year == 0 && shape.Month == 0 && shape.Day == 0 {
		*d = Date{}
		return nil
	}
	*d = NewDate(shape.Year, shape.Month, shape.Day)
	return nil
}

// Today is the day on this machine, in this machine's own zone — the operator's
// local day is the one that matters for a deadline.
func Today() Date {
	now := time.Now()
	return NewDate(now.Year(), now.Month(), now.Day())
}

// DaysBetween counts whole days from a to b, negative when b is earlier.
func DaysBetween(a, b Date) int {
	if a.Zero() || b.Zero() {
		return 0
	}
	return int(b.Time().Sub(a.Time()).Hours() / 24)
}

// IndianFinancialYearEnd is 31 March of the financial year containing d. The
// Indian financial year runs 1 April to 31 March: a supply on 10 May 2026 falls
// in FY 2026-27, ending 31 March 2027; a supply on 10 February 2026 falls in
// FY 2025-26, ending 31 March 2026.
func IndianFinancialYearEnd(d Date) Date {
	if d.Zero() {
		return Date{}
	}
	endYear := d.Year
	if d.Month >= time.April {
		endYear = d.Year + 1
	}
	return NewDate(endYear, time.March, 31)
}

// GSTCreditNoteDeadline is the 30 November following the end of the financial
// year in which the supply (the repair) was made — the outer statutory limit
// under CGST section 34(2) for declaring a credit note. The provision also caps
// it at the date the annual return is furnished, if earlier; that date is the
// operator's own and is surfaced as a caveat rather than computed here.
func GSTCreditNoteDeadline(supplyDate Date) Date {
	fyEnd := IndianFinancialYearEnd(supplyDate)
	if fyEnd.Zero() {
		return Date{}
	}
	return NewDate(fyEnd.Year, time.November, 30)
}
