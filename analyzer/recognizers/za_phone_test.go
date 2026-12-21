package recognizers

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// Synthetic South African numbers: shapes only, not taken from any directory.

func TestIntlbZAPhoneRecognizer_Gaps(t *testing.T) {
	r := NewZAPhoneRecognizer()
	// International forms: context-free, 0.8.
	for _, c := range []struct{ text, want string }{
		{"+27 (0)82 555 1234", "+27 (0)82 555 1234"},
		{"x +27 (0) 11 114 0000 y", "+27 (0) 11 114 0000"},
		{"+27(0)825551234", "+27(0)825551234"},
		{"0027 82 555 1234", "0027 82 555 1234"},
		{"+27 82 555 12 34", "+27 82 555 12 34"},
	} {
		f := intlbWant(t, r, c.text, "PHONE_NUMBER", c.want)
		intlbScore(t, f, 0.8)
	}
	// National and bare-27 forms: need a phone word, 0.6.
	for _, c := range []struct{ text, want string }{
		{"Cell: 082 555 12 34", "082 555 12 34"},
		{"Tel 082 5551234", "082 5551234"},
		{"toll-free tel 0800 123 456", "0800 123 456"},
		{"selfoon 072-555-1234", "072-555-1234"},
		{"whatsapp 27 82 555 1234", "27 82 555 1234"},
		{"Müller, Telefoon 011 114 0000", "011 114 0000"},
	} {
		f := intlbWant(t, r, c.text, "PHONE_NUMBER", c.want)
		intlbScore(t, f, 0.6)
	}
	for _, neg := range []string{
		"ref 082 555 12 34",     // national form without a phone word
		"ref 27 82 555 1234",    // bare 27 form without a phone word
		"tel 092 555 1234",      // 09x is premium / machine, not covered
		"+28 82 555 1234",       // other country code
		"tel 082 555 123",       // nine digits
		"tel 082\n555\n1234",    // newlines never join digits
		"tel 2026-01-01",        // date
		"+27 (0)82 555 12345 6", // too many digits after the area code
	} {
		for _, f := range intlbRun(t, r, neg) {
			// A shorter valid prefix is allowed only if it does not end
			// inside a digit run (the \b in the pattern).
			t.Errorf("on %q: unexpected %+v %q", neg, f, neg[f.Start:f.End])
		}
	}
}

// TestIntlbZAPhoneRecognizer_NoSharedBoost pins that the ZA gate words are not
// added to the engine-wide PHONE_NUMBER context boost, so existing phone
// recognizers' scores do not change.
func TestIntlbZAPhoneRecognizer_NoSharedBoost(t *testing.T) {
	r := NewZAPhoneRecognizer()
	cp, ok := r.(analyzer.ContextProvider)
	if !ok {
		t.Fatal("ZAPhoneRecognizer should implement ContextProvider (returning nil)")
	}
	if kw := cp.ContextKeywords(); kw != nil {
		t.Fatalf("ContextKeywords = %v, want nil", kw)
	}
	kws := analyzer.CollectContextKeywords([]analyzer.EntityRecognizer{NewPhoneRecognizer(), r})
	for _, w := range kws["PHONE_NUMBER"] {
		if w == "selfoon" || w == "whatsapp" {
			t.Fatalf("ZA gate word %q leaked into the shared PHONE_NUMBER boost list", w)
		}
	}
}
