package reconcile

import "testing"

// Trap: money as binary floats, and commas stripped or misread. These tests pin
// that amounts are exact integer minor units and that a comma is only ever a
// well-formed thousands separator.

func TestParseMoney(t *testing.T) {
	ok := []struct {
		in   string
		want Money
	}{
		{"0", 0},
		{"0.00", 0},
		{"100", 10000},
		{"1234.50", 123450},
		{"1234.5", 123450},   // one decimal place padded
		{".50", 50},          // leading dot
		{"1,234.50", 123450}, // international grouping
		{"100,000", 10000000},
		{"1,00,000", 10000000},      // Indian one lakh
		{"12,34,567.89", 123456789}, // Indian grouping with paise
		{"1,000", 100000},
		{"₹1,234.50", 123450},
		{"Rs. 500", 50000},
		{"PHP 80.50", 8050},
		{" 42 ", 4200},
	}
	for _, c := range ok {
		got, err := ParseMoney(c.in)
		if err != nil {
			t.Errorf("ParseMoney(%q) errored: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseMoney(%q) = %d, want %d", c.in, got, c.want)
		}
	}

	bad := []string{
		"",        // nothing
		"-5",      // negative
		"1,5",     // not a thousands group (the 1,5->15 bug)
		"80,50",   // decimal comma, or a malformed group (the 80,50->8050 bug)
		"1,00,00", // malformed Indian group
		"1,0000",  // malformed international group
		"12.345",  // three decimal places
		"1.2.3",   // two decimal points
		"abc",
		"10,00,00,00,00,00,00,00,00,000", // absurdly large
	}
	for _, in := range bad {
		if _, err := ParseMoney(in); err == nil {
			t.Errorf("ParseMoney(%q) should have been refused", in)
		}
	}
}

// Every value the tool writes back into a form must read in again through the
// same parser. One earlier tool refused all commas while pre-filling its own
// form with a grouped number, so nothing could be saved.
func TestMoneyRoundTrip(t *testing.T) {
	for _, m := range []Money{0, 1, 99, 100, 123450, 10000000, 123456789, 999999999999} {
		s := FormatMoney(m)
		back, err := ParseMoney(s)
		if err != nil {
			t.Fatalf("FormatMoney(%d) = %q did not re-parse: %v", m, s, err)
		}
		if back != m {
			t.Errorf("round trip of %d went through %q and came back %d", m, s, back)
		}
	}
}

func TestFormatMoney(t *testing.T) {
	cases := map[Money]string{
		0:         "0.00",
		5:         "0.05",
		50:        "0.50",
		123450:    "1,234.50",
		10000000:  "100,000.00",
		123456789: "1,234,567.89",
	}
	for m, want := range cases {
		if got := FormatMoney(m); got != want {
			t.Errorf("FormatMoney(%d) = %q, want %q", m, got, want)
		}
	}
}

// An exact claim settled for the exact amount must reconcile to zero — the
// thing a float cannot promise.
func TestExactReconcilesToZero(t *testing.T) {
	claim, _ := ParseMoney("1,234.50")
	settled, _ := ParseMoney("1234.50")
	if claim-settled != 0 {
		t.Fatalf("1234.50 claimed minus 1234.50 settled is %d, not 0", claim-settled)
	}
}
