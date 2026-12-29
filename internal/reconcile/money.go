package reconcile

import (
	"fmt"
	"regexp"
	"strings"
)

// Money is an amount in integer minor units — paise for the rupee, centavos for
// the peso. Every figure in a warranty claim is somebody's money owed or paid,
// so none of it is ever a binary float: a claim of 1,234.50 is stored as the
// integer 123450 and reconciles to exactly zero against a settlement of the
// same figure, which a float cannot promise. The unit is always two decimal
// places; both currencies this tool serves divide into a hundred.
type Money int64

// MinorPerMajor is the number of minor units in one major unit. INR and PHP
// both use 100. It is stated in one place so the parser, the formatter and the
// tests cannot disagree about it.
const MinorPerMajor = 100

// These two patterns are the whole of what a grouped integer may look like.
// A comma is a thousands separator or it is nothing: "1,5" and "80,50" are
// refused rather than silently read as 15 or 8050 (a real bug that shipped in
// three earlier tools). Both groupings are accepted on input because this tool
// serves India and the Philippines; the formatter writes the international one.
var (
	intlGrouping   = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)       // 100,000
	indianGrouping = regexp.MustCompile(`^\d{1,2}(,\d{2})*,\d{3}$`) // 1,00,000
	plainInteger   = regexp.MustCompile(`^\d+$`)
)

// ParseMoney reads an amount a person typed into an integer number of minor
// units. It is the single parser for every money field, so a value the tool
// writes back into a form (FormatMoney) reads in again through exactly this
// code and nothing can round-trip wrongly.
//
// It accepts an optional currency symbol or code, digit groups in either the
// Indian or the international style, and up to two decimal places after a full
// stop. It refuses a bare comma group that is not a well-formed separator, a
// decimal comma, and more than two decimal places — each of these loudly,
// naming what was typed, rather than guessing a number from it.
func ParseMoney(raw string) (Money, error) {
	s := strings.TrimSpace(raw)
	// Drop a currency marker if the person typed one: ₹, Rs, Rs., P, PHP, INR, ₱.
	for _, sym := range []string{"₹", "₱", "Rs.", "Rs", "INR", "PHP", "P"} {
		if strings.HasPrefix(s, sym) {
			s = strings.TrimSpace(s[len(sym):])
			break
		}
	}
	if s == "" {
		return 0, fmt.Errorf("enter an amount")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%q is negative: a claim or a settlement amount cannot be below zero", raw)
	}
	if strings.Count(s, ".") > 1 {
		return 0, fmt.Errorf("%q has more than one decimal point", raw)
	}

	intPart, fracPart := s, ""
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart, fracPart = s[:dot], s[dot+1:]
	}
	if intPart == "" {
		intPart = "0" // ".50" means half a unit
	}

	switch {
	case plainInteger.MatchString(intPart):
	case intlGrouping.MatchString(intPart):
	case indianGrouping.MatchString(intPart):
	default:
		return 0, fmt.Errorf("%q is not a whole amount: use digits, with commas only as thousands separators (1,00,000 or 100,000)", raw)
	}
	digits := strings.ReplaceAll(intPart, ",", "")
	if len(digits) > 15 {
		return 0, fmt.Errorf("%q is too large", raw)
	}

	// Fraction: 0, 1 or 2 digits, no more. Refusing a third digit is deliberate
	// — silently dropping it would under- or over-state the money.
	if fracPart != "" && !plainInteger.MatchString(fracPart) {
		return 0, fmt.Errorf("%q is not an amount: the part after the decimal point must be digits", raw)
	}
	if len(fracPart) > 2 {
		return 0, fmt.Errorf("%q has more than two decimal places; an amount is to the paise or centavo", raw)
	}
	for len(fracPart) < 2 {
		fracPart += "0"
	}

	var value Money
	for _, c := range digits {
		value = value*10 + Money(c-'0')
	}
	value *= MinorPerMajor
	fracVal := 0
	for _, c := range fracPart { // fracPart is exactly two digits here
		fracVal = fracVal*10 + int(c-'0')
	}
	value += Money(fracVal) // 0..99 minor units
	return value, nil
}

// FormatMoney renders minor units as a grouped decimal with two places, in the
// international grouping (1,234.50). Its output always re-parses through
// ParseMoney, which a test pins.
func FormatMoney(m Money) string {
	neg := m < 0
	if neg {
		m = -m
	}
	major := int64(m) / MinorPerMajor
	minor := int64(m) % MinorPerMajor
	grouped := groupThousands(fmt.Sprintf("%d", major))
	out := fmt.Sprintf("%s.%02d", grouped, minor)
	if neg {
		out = "-" + out
	}
	return out
}

// groupThousands inserts commas every three digits from the right.
func groupThousands(digits string) string {
	n := len(digits)
	if n <= 3 {
		return digits
	}
	var b strings.Builder
	lead := n % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(digits[:lead])
	for i := lead; i < n; i += 3 {
		b.WriteByte(',')
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}
