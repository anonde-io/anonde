package recognizers

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityIntlB (international set B) unit tests. Every identifier below is
// SYNTHETIC: built to satisfy (or, in the negative cases, to break) the
// documented format and check digit. None is a real person's or company's
// number. The helpers here are shared by kr_ids_test.go, ng_ids_test.go,
// ph_ids_test.go and za_phone_test.go.

// intlbRun runs one recognizer on text and fails the test on error.
func intlbRun(t *testing.T, r analyzer.EntityRecognizer, text string) []analyzer.RecognizerResult {
	t.Helper()
	out, err := r.Analyze(context.Background(), text, nil, "en")
	if err != nil {
		t.Fatalf("%s.Analyze(%q): %v", r.Name(), text, err)
	}
	return out
}

// intlbWant asserts exactly one finding, of entity, whose span is exactly
// the substring want (checked by bytes, so multibyte text before the ID
// proves the offsets are byte offsets landing on the ID itself). It returns
// the finding.
func intlbWant(t *testing.T, r analyzer.EntityRecognizer, text, entity, want string) analyzer.RecognizerResult {
	t.Helper()
	out := intlbRun(t, r, text)
	if len(out) != 1 {
		t.Fatalf("%s on %q: want 1 finding %q, got %d: %+v", r.Name(), text, want, len(out), out)
	}
	f := out[0]
	if got := text[f.Start:f.End]; got != want || f.EntityType != entity {
		t.Fatalf("%s on %q: want %s %q, got %s %q (%+v)", r.Name(), text, entity, want, f.EntityType, got, f)
	}
	if f.RecognizerName != r.Name() {
		t.Fatalf("%s: finding carries RecognizerName %q", r.Name(), f.RecognizerName)
	}
	if math.Abs(f.Score*20-math.Round(f.Score*20)) > 1e-9 {
		t.Fatalf("%s: score %v is not a multiple of 0.05 (the bench NER canary would count it as model output)", r.Name(), f.Score)
	}
	return f
}

// intlbNone asserts the recognizer emits nothing on text.
func intlbNone(t *testing.T, r analyzer.EntityRecognizer, text string) {
	t.Helper()
	if out := intlbRun(t, r, text); len(out) != 0 {
		t.Fatalf("%s on %q: want no finding, got %+v", r.Name(), text, out)
	}
}

// intlbScore asserts a finding's score.
func intlbScore(t *testing.T, f analyzer.RecognizerResult, want float64) {
	t.Helper()
	if math.Abs(f.Score-want) > 1e-9 {
		t.Fatalf("%s: score %v, want %v", f.RecognizerName, f.Score, want)
	}
}

// --- shared helpers --------------------------------------------------------

func TestIntlbValidDate(t *testing.T) {
	ok := [][3]int{{95, 1, 1}, {0, 2, 29}, {88, 2, 29}, {4, 2, 29}, {99, 12, 31}, {50, 4, 30}}
	for _, d := range ok {
		if !intlbValidDate(d[0], d[1], d[2]) {
			t.Errorf("intlbValidDate%v = false, want true", d)
		}
	}
	bad := [][3]int{{1, 2, 29}, {99, 2, 29}, {50, 4, 31}, {50, 13, 1}, {50, 0, 1}, {50, 1, 0}, {50, 1, 32}, {100, 1, 1}}
	for _, d := range bad {
		if intlbValidDate(d[0], d[1], d[2]) {
			t.Errorf("intlbValidDate%v = true, want false", d)
		}
	}
}

// TestIntlbEmbedded pins the guard every ParityIntlB recognizer runs behind: a
// match that is only part of a longer number, URL or e-mail address is
// dropped (byte offsets; the multibyte prefix proves they are bytes).
func TestIntlbEmbedded(t *testing.T) {
	cases := []struct {
		text, match string
		want        bool
	}{
		{"TIN 123-456-789 ok", "123-456-789", false},
		{"TIN: 123-456-789", "123-456-789", false},
		{"(123-456-789)", "123-456-789", false},
		{"Müller, NIN 12345678901.", "12345678901", false},
		{"NIN:12345678901", "12345678901", false},
		{"CA 123-456 ok", "CA 123-456", false},
		// Tail of a phone number with a country code.
		{"call +234 803 123 4567", "234 803 123", true},
		{"VAT reg +27 4123456784", "4123456784", true},
		{"+1-2025550126", "2025550126", true},
		// Head or tail of a longer digit run.
		{"hotline 917 123 456 7890", "917 123 456", true},
		{"NHS 123 456 7890", "NHS 123 456", true},
		{"NHS 123 456-7890", "NHS 123 456", true},
		{"a 12 3456789012 b", "3456789012", true},
		{"K2015/123456/07", "K2015/123456", true},
		{"ref 1234567891.5", "1234567891", true},
		// Two spaces or a word between: not a continuation.
		{"TIN 123456789  4", "123456789", false},
		{"TIN 123456789 or 4", "123456789", false},
		// Inside a URL or an e-mail address.
		{"see https://example.ng/verify/12345678901 now", "12345678901", true},
		{"(HTTPS://x.example/a?id=4501234567)", "4501234567", true},
		{"www.example.ph/u/002848290315", "002848290315", true},
		{"mail 123456789@example.com", "123456789", true},
		// Only partly inside: the e-mail match starts within the finding,
		// which is kept, and the resolver gives each its own bytes.
		{"Tel. 030 1234567-anna.mueller@praxis.de", "030 1234567", false},
		{`{"website":"https://example.ph","tin":"123-456-789-000"}`, "123-456-789-000", true}, // urlRE runs to the end of the token
		// A closing parenthesis after a digit: area code or "+CC (0)".
		{"TIN desk (02) 123 456 789", "123 456 789", true},
		{"NIN (0803) 12345678901", "12345678901", true},
		{"SARS: +49 (0)3012345678", "3012345678", true},
		{"TIN (BIR) 123-456-789", "123-456-789", false},
		// Other fields of a token that holds a URL or e-mail address.
		{`{"name":"Jane Doe","nin":"12345678901","email":"jane@example.com"}`, "12345678901", false},
		{`{"tin":"123-456-789-000","website":"https://example.ph"}`, "123-456-789-000", false},
		{"NIN 12345678901;jane@example.com", "12345678901", false},
		// Postal code and town (DEPostalCodeRecognizer's "PLZ City").
		{"Vehicle registration: NE 68501 Lincoln", "NE 68501", true},
		{"사업자등록번호 123-45-67891 Seoul", "123-45-67891", true},
		{"number plate CY 12345 Österreich", "CY 12345", true},
		{"number plate CY 12345 parked", "CY 12345", false},
		{"number plate CY 12345 USA", "CY 12345", false},
		{"NIN 12345678901 Berlin", "12345678901", false},
	}
	for _, c := range cases {
		i := strings.Index(c.text, c.match)
		if got := intlbEmbedded(c.text, i, i+len(c.match)); got != c.want {
			t.Errorf("intlbEmbedded(%q, %q) = %v, want %v", c.text, c.match, got, c.want)
		}
	}
}

// TestIntlbTiered_MergesAndStamps checks the tier wrapper: identical spans
// from two tiers keep the higher score, and every finding carries the
// wrapper's name and entity.
func TestIntlbTiered_MergesAndStamps(t *testing.T) {
	r := &intlbTieredRecognizer{name: "XXTestRecognizer", entity: "XX_TEST", languages: []string{"*"}, context: []string{"code"}}
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{{`\b\d{4}\b`, 0.3}}, nil, nil, false),
		intlbTier(r, [][2]any{{`\b\d{4}\b`, 0.6}}, nil, nil, true),
	}
	// Context present: both tiers fire on the same span, the higher wins.
	f := intlbWant(t, r, "code 1234", "XX_TEST", "1234")
	intlbScore(t, f, 0.6)
	// No context: only the ungated tier fires.
	f = intlbWant(t, r, "ref 1234", "XX_TEST", "1234")
	intlbScore(t, f, 0.3)
	kw := r.ContextKeywords()
	if len(kw["XX_TEST"]) != 1 {
		t.Fatalf("ContextKeywords = %v", kw)
	}
}

// TestParityIntlB_Registry pins the ParityIntlB recognizer set: unique names that
// follow New<Country><Thing>Recognizer / <Country><Thing>Recognizer, one
// entity each, language "*".
func TestParityIntlB_Registry(t *testing.T) {
	recs := ParityIntlB()
	if len(recs) != 18 {
		t.Fatalf("ParityIntlB returns %d recognizers, want 18", len(recs))
	}
	seen := map[string]bool{}
	for _, r := range recs {
		n := r.Name()
		if seen[n] {
			t.Errorf("duplicate Name() %q", n)
		}
		seen[n] = true
		if len(n) < 2 || !(n[:2] == "KR" || n[:2] == "NG" || n[:2] == "PH" || n[:2] == "ZA") || n[len(n)-len("Recognizer"):] != "Recognizer" {
			t.Errorf("Name() %q does not follow <Country><Thing>Recognizer", n)
		}
		if len(r.SupportedEntities()) != 1 {
			t.Errorf("%s supports %v, want one entity", n, r.SupportedEntities())
		}
		if l := r.SupportedLanguages(); len(l) != 1 || l[0] != "*" {
			t.Errorf("%s languages %v, want [*]", n, l)
		}
	}
}

// --- ZA_ID_NUMBER ----------------------------------------------------------

func TestIntlbValidZAID(t *testing.T) {
	// Luhn check digits computed by hand, e.g. 950101014708?: odd positions
	// 9+0+0+0+4+0 = 13; even positions 511178*2 = 1022356, digit sum 19;
	// total 32, check (10-2)%10 = 8.
	valid := []string{
		"9501010147088", // 1995-01-01, female, citizen
		"8802295123088", // 1988-02-29 (leap), male, citizen
		"0002291234082", // 2000-02-29 (leap)
		"7508125001185", // permanent resident (C=1)
		"0106150234081",
	}
	for _, s := range valid {
		if !intlbValidZAID(s) {
			t.Errorf("intlbValidZAID(%q) = false, want true", s)
		}
	}
	invalid := map[string]string{
		"9501010147087":  "wrong Luhn check digit",
		"9513010147083":  "month 13",
		"0102290234089":  "Feb 29 in a non-leap year",
		"9501010147388":  "citizenship digit 3",
		"950101014708":   "12 digits",
		"95010101470888": "14 digits",
		"95010101470X8":  "non-digit",
	}
	for s, why := range invalid {
		if intlbValidZAID(s) {
			t.Errorf("intlbValidZAID(%q) = true, want false (%s)", s, why)
		}
	}
}

func TestIntlbZAIDNumberRecognizer(t *testing.T) {
	r := NewZAIDNumberRecognizer()
	// Always on: no context needed.
	f := intlbWant(t, r, "ref 9501010147088 ok", "ZA_ID_NUMBER", "9501010147088")
	intlbScore(t, f, 1.0)
	intlbWant(t, r, "ID number: 950101 0147 088.", "ZA_ID_NUMBER", "950101 0147 088")
	intlbWant(t, r, "Müller, ID-nommer 950101-0147-088", "ZA_ID_NUMBER", "950101-0147-088")
	// The old index digit (A) is not checked: a valid ID with A=0 still
	// matches (SARS accepts old non-barcoded numbers).
	intlbWant(t, r, "id 9501010147005", "ZA_ID_NUMBER", "9501010147005")
	for _, neg := range []string{
		"id 9501010147087",  // Luhn fails
		"id 9513010147083",  // month 13
		"id 9501010147388",  // citizenship 3
		"call 082 555 1234", // phone
		"IBAN DE89370400440532013000",
		"order 1234567890123",     // not a date
		"95010101470880 is long",  // 14 digits
		"2026-01-01 12:00:00.000", // timestamp
	} {
		intlbNone(t, r, neg)
	}
}

// --- ZA passport -----------------------------------------------------------

func TestIntlbZAPassportRecognizer(t *testing.T) {
	r := NewZAPassportRecognizer()
	intlbWant(t, r, "Passport number: A01234567", "ZA_PASSPORT", "A01234567")
	intlbWant(t, r, "paspoort M00012345", "ZA_PASSPORT", "M00012345")
	intlbWant(t, r, "official passport E01234567", "ZA_PASSPORT", "E01234567")
	intlbNone(t, r, "ref A01234567")               // no context
	intlbNone(t, r, "passport B01234567")          // prefix not used
	intlbNone(t, r, "passport A0123456")           // too short
	intlbNone(t, r, "passport a01234567")          // lower case
	intlbNone(t, r, "passport number A012345678x") // runs on
}

// --- ZA income tax ---------------------------------------------------------

func TestIntlbZAIncomeTaxNumberRecognizer(t *testing.T) {
	r := NewZAIncomeTaxNumberRecognizer()
	// Luhn check digits: 012345678? -> 0*2+1+2*2+3+4*2+5+(6*2->3)+7+(8*2->7)
	// = 38, check 2. 123456789? -> 7; 934567890? -> 9.
	f := intlbWant(t, r, "SARS tax reference 0123456782", "ZA_INCOME_TAX_NUMBER", "0123456782")
	intlbScore(t, f, 0.6)
	intlbWant(t, r, "income tax number: 1234567897", "ZA_INCOME_TAX_NUMBER", "1234567897")
	intlbWant(t, r, "belastingnommer 9345678909", "ZA_INCOME_TAX_NUMBER", "9345678909")
	intlbNone(t, r, "ref 0123456782")                  // no context
	intlbNone(t, r, "SARS tax reference 0123456781")   // Luhn fails
	intlbNone(t, r, "SARS tax reference 4567890126")   // leading 4 is VAT
	intlbNone(t, r, "SARS tax reference 5123456782")   // leading 5 not issued
	intlbNone(t, r, "SARS tax reference 01234567820")  // 11 digits
	intlbNone(t, r, "tax number 012 345 6782 on file") // printed as a phone
}

// --- ZA VAT ----------------------------------------------------------------

func TestIntlbZAVATNumberRecognizer(t *testing.T) {
	r := NewZAVATNumberRecognizer()
	intlbWant(t, r, "VAT registration number 4123456784", "ZA_VAT_NUMBER", "4123456784")
	intlbWant(t, r, "BTW-nommer: 4987654321", "ZA_VAT_NUMBER", "4987654321")
	intlbNone(t, r, "invoice 4123456784")    // no context
	intlbNone(t, r, "VAT number 3123456784") // must start with 4
	intlbNone(t, r, "VAT DE123456789")       // German VAT ID
	// A bare "VAT" is not a gate word: purchase orders on invoices.
	intlbNone(t, r, "Invoice incl. VAT 19%. Purchase order 4501234567.")
	intlbNone(t, r, "PO 4500012345 (VAT included)")
	// Tail of a phone number with a country code.
	intlbNone(t, r, "VAT reg +27 4123456784")
}

// --- ZA driver's licence ---------------------------------------------------

func TestIntlbZADriverLicenseRecognizer(t *testing.T) {
	r := NewZADriverLicenseRecognizer()
	intlbWant(t, r, "Driving licence number 70120045KLMN on file", "ZA_DRIVER_LICENSE", "70120045KLMN")
	intlbWant(t, r, "rybewys 1234567A89", "ZA_DRIVER_LICENSE", "1234567A89")
	intlbNone(t, r, "ref 70120045KLMN")                     // no context
	intlbNone(t, r, "driving licence 701200451234")         // no letter
	intlbNone(t, r, "driving licence 12345AB")              // too short
	intlbNone(t, r, "driving licence 1234567890ABCDE")      // too long
	intlbNone(t, r, "driving licence 9501010147088 (ID)")   // ZA ID shape, no letter
	intlbNone(t, r, "Software license number 12345678AB")   // not a driving word
	intlbNone(t, r, "License no. 2026123456XY for Windows") // not a driving word
}

// --- ZA company registration -----------------------------------------------

func TestIntlbZACompanyRegistrationRecognizer(t *testing.T) {
	r := NewZACompanyRegistrationRecognizer()
	intlbWant(t, r, "Reg No: 2015/123456/07", "ZA_COMPANY_REGISTRATION", "2015/123456/07")
	intlbWant(t, r, "Example (Pty) Ltd 2000/482913/07", "ZA_COMPANY_REGISTRATION", "2000/482913/07")
	intlbWant(t, r, "close corporation CK 1998/012345/23", "ZA_COMPANY_REGISTRATION", "CK 1998/012345/23")
	intlbWant(t, r, "registration number K1998/012345", "ZA_COMPANY_REGISTRATION", "K1998/012345")
	intlbNone(t, r, "see 2015/123456/07")                  // no context
	intlbNone(t, r, "registration number 2015/12/07")      // a date
	intlbNone(t, r, "registration number 2115/123456/07")  // year out of range
	intlbNone(t, r, "registration number 2015/1234567/07") // seven-digit sequence
}

// --- ZA traffic register number --------------------------------------------

func TestIntlbZATrafficRegisterNumberRecognizer(t *testing.T) {
	r := NewZATrafficRegisterNumberRecognizer()
	f := intlbWant(t, r, "traffic register number 4512345678901", "ZA_TRAFFIC_REGISTER_NUMBER", "4512345678901")
	intlbScore(t, f, 0.6)
	intlbNone(t, r, "ref 4512345678901")              // no context
	intlbNone(t, r, "TRN 9501010147088")              // a valid ZA ID is ZA_ID_NUMBER's
	intlbNone(t, r, "traffic register number 451234") // too short
}

// --- ZA licence plate ------------------------------------------------------

func TestIntlbZALicensePlateRecognizer(t *testing.T) {
	r := NewZALicensePlateRecognizer()
	for _, c := range []struct{ text, want string }{
		{"number plate XY 12 ZW GP", "XY 12 ZW GP"},
		{"number plate XY12ZWGP", "XY12ZWGP"},
		{"licence plate BB 00 CC ZN", "BB 00 CC ZN"},
		{"registration number BCD 123 EC", "BCD 123 EC"},
		{"plate HJK 456 GP", "HJK 456 GP"},
		{"plate KLM 789 L", "KLM 789 L"},
		{"number plate CAA 123-456", "CAA 123-456"},
		{"number plate CY 12345", "CY 12345"},
		{"number plate ND 123-456", "ND 123-456"},
		{"number plate CA 123 456", "CA 123 456"},
		{"number plate CJ 123", "CJ 123"},
		{"number plate 015 SBZ EC", "015 SBZ EC"},
	} {
		intlbWant(t, r, c.text, "ZA_LICENSE_PLATE", c.want)
	}
	intlbNone(t, r, "see XY 12 ZW GP")                      // no context
	intlbNone(t, r, "registration number NHS 123 456 7890") // head of a longer number
	intlbNone(t, r, "number plate NHS GP")                  // personalised shape, not covered
	intlbNone(t, r, "number plate CA 12")                   // town code needs 3+ digits
	intlbNone(t, r, "registration number 2015/123456/07")   // company number
	// ISO 4217 currency codes with an amount are not town codes.
	intlbNone(t, r, "Registration number pending. Fee: CHF 1 250")
	intlbNone(t, r, "Vehicle registration fee NGN 150 000")
	intlbNone(t, r, "plate fee CAD 450")
	intlbNone(t, r, "number plate fee: CNY 300")
	intlbNone(t, r, "Reg No: 12345, total NOK 1 200")
	intlbNone(t, r, "number plate CA 1 250") // 1+3 grouping is an amount
}
