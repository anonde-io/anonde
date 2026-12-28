package recognizers_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// Engine-level tests: the KR, NG, PH and ZA recognizers inside the default
// engine, pinning which finding wins on a shared surface. Every winner
// outscores the other findings on its span, because the engine's sort is
// unstable on ties.

// intlbRecognizers returns the KR, NG, PH and ZA recognizers (KR_RRN aside).
func intlbRecognizers() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		recognizers.NewKRBRNRecognizer(),
		recognizers.NewKRFRNRecognizer(),
		recognizers.NewKRDriverLicenseRecognizer(),
		recognizers.NewKRPassportRecognizer(),
		recognizers.NewNGNINRecognizer(),
		recognizers.NewNGVehicleRegistrationRecognizer(),
		recognizers.NewPHPassportRecognizer(),
		recognizers.NewPHTINRecognizer(),
		recognizers.NewPHUMIDRecognizer(),
		recognizers.NewZAIDNumberRecognizer(),
		recognizers.NewZAPassportRecognizer(),
		recognizers.NewZAIncomeTaxNumberRecognizer(),
		recognizers.NewZAVATNumberRecognizer(),
		recognizers.NewZADriverLicenseRecognizer(),
		recognizers.NewZACompanyRegistrationRecognizer(),
		recognizers.NewZATrafficRegisterNumberRecognizer(),
		recognizers.NewZALicensePlateRecognizer(),
		recognizers.NewZAPhoneRecognizer(),
	}
}

// TestParityIntlB_Registry pins unique names, one entity each, language "*".
func TestParityIntlB_Registry(t *testing.T) {
	recs := intlbRecognizers()
	if len(recs) != 18 {
		t.Fatalf("intlbRecognizers returns %d recognizers, want 18", len(recs))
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

func intlbAnalyze(t *testing.T, eng *analyzer.AnalyzerEngine, lang, text string) []analyzer.RecognizerResult {
	t.Helper()
	res, err := eng.Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language: lang, ScoreThreshold: 0.3, RemoveConflicts: true,
	})
	if err != nil {
		t.Fatalf("Analyze(%q): %v", text, err)
	}
	return res
}

// intlbFindingFor returns the finding whose span is exactly want.
func intlbFindingFor(res []analyzer.RecognizerResult, text, want string) (analyzer.RecognizerResult, bool) {
	i := strings.Index(text, want)
	if i < 0 {
		return analyzer.RecognizerResult{}, false
	}
	for _, r := range res {
		if r.Start == i && r.End == i+len(want) {
			return r, true
		}
	}
	return analyzer.RecognizerResult{}, false
}

func TestParityIntlB_EngineWinners(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	cases := []struct {
		lang, text, span, entity, why string
	}{
		// Each entity, detected end to end.
		{"en", "사업자등록번호: 123-45-67891", "123-45-67891", "KR_BRN", ""},
		{"en", "BRN 1234567891", "1234567891", "KR_BRN", ""},
		{"en", "외국인등록번호 900101-5123467", "900101-5123467", "KR_FRN", ""},
		{"en", "운전면허번호 11-20-123456-01", "11-20-123456-01", "KR_DRIVER_LICENSE", ""},
		{"en", "운전면허 서울 05-123456-78", "서울 05-123456-78", "KR_DRIVER_LICENSE", ""},
		{"en", "Korean passport M482K9031", "M482K9031", "KR_PASSPORT", ""},
		{"en", "NIN: 12345678901", "12345678901", "NG_NIN", ""},
		{"en", "plate number KTU-482AB", "KTU-482AB", "NG_VEHICLE_REGISTRATION", ""},
		{"en", "Philippine passport P4829031B", "P4829031B", "PH_PASSPORT", ""},
		{"en", "TIN 123-456-789-000", "123-456-789-000", "PH_TIN", ""},
		{"en", "UMID CRN 0028-4829031-5", "0028-4829031-5", "PH_UMID", ""},
		{"en", "ID number: 950101 0147 088", "950101 0147 088", "ZA_ID_NUMBER", "grouped form: no CREDIT_CARD / KR_RRN surface"},
		{"en", "SARS tax number 1234567897", "1234567897", "ZA_INCOME_TAX_NUMBER", ""},
		{"en", "VAT number 4123456784", "4123456784", "ZA_VAT_NUMBER", ""},
		{"en", "driving licence 70120045KLMN", "70120045KLMN", "ZA_DRIVER_LICENSE", ""},
		{"en", "Reg No: 2015/123456/07", "2015/123456/07", "ZA_COMPANY_REGISTRATION", ""},
		{"en", "number plate BC 12 DF GP", "BC 12 DF GP", "ZA_LICENSE_PLATE", ""},
		{"en", "Cell: 082 555 12 34", "082 555 12 34", "PHONE_NUMBER", "gap form, ZAPhoneRecognizer"},
		{"en", "call +27 (0)82 555 1234", "+27 (0)82 555 1234", "PHONE_NUMBER", "gap form, ZAPhoneRecognizer"},
		{"en", "Kontakt: Müller, 0027 82 555 1234", "0027 82 555 1234", "PHONE_NUMBER", "multibyte text before the span"},
		{"en", `{"name":"Jane Doe","nin":"12345678901","email":"jane@example.com"}`, "12345678901", "NG_NIN", "minified JSON: the e-mail field does not silence the NIN"},
		{"en", `{"id_number":"830714 6231 080","email":"jane@example.co.za"}`, "830714 6231 080", "ZA_ID_NUMBER", "minified JSON"},
		{"en", "외국인등록번호는 다음과 같습니다: 900101-5123467", "900101-5123467", "KR_FRN", "Korean label a sentence away"},

		// A neighbouring number after one space is no continuation unless both form a phone number.
		{"en", "ID number 950101 0147 088 2 dependants", "950101 0147 088", "ZA_ID_NUMBER", ""},
		{"en", "NIN numbers: 12345678901 98765432109", "12345678901", "NG_NIN", ""},
		{"en", "NIN numbers: 12345678901 98765432109", "98765432109", "NG_NIN", ""},
		{"en", "VAT number 4123456784 2026", "4123456784", "ZA_VAT_NUMBER", ""},
		{"en", "외국인등록번호 900101-5123467 2명", "900101-5123467", "KR_FRN", ""},
		{"en", "TIN 123-456-789-000 2", "123-456-789-000", "PH_TIN", ""},
		{"en", "Reg No: 2015/123456/07 2016", "2015/123456/07", "ZA_COMPANY_REGISTRATION", ""},
		{"en", "Born 1995-01-01 950101 0147 088", "950101 0147 088", "ZA_ID_NUMBER", ""},
		{"en", "UMID CRN 0028-4829031-5 7", "0028-4829031-5", "PH_UMID", "not left to RomanianPhone's '0028-4829031'"},
		{"en", "TIN hotline 917 123 456 7890 open", "917 123 456 7890", "PH_TIN", "four-digit branch: one finding, not a PH_TIN head and a phone tail"},
		{"en", "TIN: 123-456-789-0001 issued", "123-456-789-0001", "PH_TIN", "four-digit branch"},
		// A span that starts or ends with a letter is no part of a longer number.
		{"en", "Philippine passport P4829031B 2 copies", "P4829031B", "PH_PASSPORT", ""},
		{"en", "plate HJK 456 GP 2024", "HJK 456 GP", "ZA_LICENSE_PLATE", ""},
		{"en", "driving licence 70120045KLMN 1", "70120045KLMN", "ZA_DRIVER_LICENSE", ""},
		{"en", "운전면허 2 서울 05-123456-78", "서울 05-123456-78", "KR_DRIVER_LICENSE", ""},
		// Five digits and a capitalised word: the PLZ-town rule is German-only.
		{"en", "BRN 123-45-67891 Kim Min-jun", "123-45-67891", "KR_BRN", "not left to USZip's '67891'"},
		{"en", "Business registration number 123-45-67891 Please confirm.", "123-45-67891", "KR_BRN", ""},
		{"en", "TIN 123 456 789 00000 Manila", "123 456 789 00000", "PH_TIN", ""},
		{"en", "number plate CY 12345 Bellville", "CY 12345", "ZA_LICENSE_PLATE", ""},

		// Overlap pins.
		{"en", "Tel: +27 82 555 12 34.", "+27 82 555 12 34", "PHONE_NUMBER",
			"ZAPhone 0.8 sorts ahead of PhoneRecognizer's shorter 0.75 '+27 82 555 12', so the last two digits stay covered"},
		{"en", "passport M48290317", "M48290317", "US_PASSPORT",
			"shared [A-Z]\\d{8} surface: existing US_PASSPORT 0.85 beats KR_PASSPORT older form 0.75"},
		{"en", "passport A01234567", "A01234567", "US_PASSPORT",
			"shared surface: US_PASSPORT 0.85 beats ZA_PASSPORT 0.8"},
		{"de", "Reisepass A01234567 (paspoort)", "A01234567", "ZA_PASSPORT",
			"US_PASSPORT is en-only"},
		{"en", "여권번호 M48290317", "M48290317", "KR_PASSPORT",
			"no English 'passport' word, so US_PASSPORT stays at 0.5 under KR 0.75"},
		{"en", "number plate ABC123GP", "ABC123GP", "ZA_LICENSE_PLATE",
			"ZA 0.85 beats NG 0.8 on a ZA province suffix"},
		{"en", "외국인등록번호 8501016123457", "8501016123457", "KR_FRN",
			"KR_FRN 0.9 beats the Romanian CNP shape's unvalidated 0.85 ID"},
		{"en", "traffic register number 4512345678901", "4512345678901", "ZA_TRAFFIC_REGISTER_NUMBER",
			"TRN 0.95 beats the Romanian CNP shape's 0.85 ID"},
		{"en", "NIN 05123456789", "05123456789", "NG_NIN",
			"NG_NIN 0.85 beats the Romanian phone shape's 0.8"},
		{"en", "UMID 002848290315", "002848290315", "PH_UMID",
			"PH_UMID 0.85 beats PH_TIN 0.8 and KR_DRIVER_LICENSE 0.75 on bare twelve digits"},
		{"en", "SARS tax number 0123456782", "0123456782", "PHONE_NUMBER",
			"known label loss: the shared PHONE_NUMBER boost word 'number' lifts the Romanian phone shape to 1.0 above ZA_INCOME_TAX_NUMBER 0.95; the span is covered"},
	}
	for _, c := range cases {
		res := intlbAnalyze(t, eng, c.lang, c.text)
		f, ok := intlbFindingFor(res, c.text, c.span)
		if !ok || f.EntityType != c.entity {
			t.Errorf("%q (%s): want %s on %q, got %+v [%s]", c.text, c.lang, c.entity, c.span, res, c.why)
		}
	}
}

// TestParityIntlB_ZAIDBareCovered: a bare ZA ID ties a 1.0 CREDIT_CARD finding, so only coverage is asserted.
func TestParityIntlB_ZAIDBareCovered(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	text := "id 9501010147088"
	f, ok := intlbFindingFor(intlbAnalyze(t, eng, "en", text), text, "9501010147088")
	if !ok || (f.EntityType != "ZA_ID_NUMBER" && f.EntityType != "CREDIT_CARD") {
		t.Fatalf("bare ZA ID not covered as ZA_ID_NUMBER or CREDIT_CARD: %+v", f)
	}
}

// intlbFPTexts are shapes the recognizers must not claim, with no context word nearby.
var intlbFPTexts = []string{
	"Invoice 4123456784 total R 1 234.50",
	"Order 123-45-67891 shipped on 2026-01-01",
	"Ticket 1234567891 closed",
	"Reference 12345678901 attached",
	"IBAN DE89 3704 0044 0532 0130 00, BIC COBADEFFXXX",
	"UUID 123e4567-e89b-12d3-a456-426614174000",
	"Version 2015/123456/07 of the dataset",
	"Flight KTU-482AB departs at 10:30",
	"Model BC 12 DF GP is in stock",
	"SKU M482K9031 and part P4829031B",
	"Batch 0028-4829031-5 printed 21.12.2026",
	"Amount: 900101-5123467 units",
	"Steuer-ID 12 345 678 903, Kundennummer 4512345678901",
	"SSN 123-45-6789, NHS 943 476 5919",
	// Prices next to plate gate words (ISO 4217 codes that look like town codes).
	"Registration number pending. Fee: CHF 1 250",
	"Vehicle registration fee NGN 150 000",
	"plate fee CAD 450, number plate fee: CNY 300",
	// Purchase orders next to a bare "VAT".
	"Invoice incl. VAT 19%. Purchase order 4501234567.",
	"PO 4500012345 (VAT included)",
	// Generic licence words, Turkish "bir".
	"Software license number 12345678AB activated",
	"Bir musteri 123456789012 numarasi ile geldi",
}

// intlbEmbeddedTexts put context words next to phone numbers whose digits a pattern could
// match in part. No ID type may be reported, and no wider finding evicted.
var intlbEmbeddedTexts = []string{
	"Okafor Ltd, TIN 12345678-0001, +234 803 123 4567",
	"BIR registered; +34 612 345 678",
	"VAT reg +27 4123456784",
	"Taxpayer +1 2025550126 reachable",
	"NIN +86 13812345678 registered",
	"business number +91 98765 43210",
	"UMID holder +63 002848290315",
	"Phone +27 830714 6231 080",
	"TIN desk (02) 123 456 789",
	"TIN (012) 345-678-901",
	"NIN (0803) 12345678901",
	"SARS: +49 (0)3012345678",
}

// intlbLinkTexts put context words next to a URL or e-mail (link) whose digits a pattern
// could match in part. An ID type there covers the whole link.
var intlbLinkTexts = []struct{ text, link string }{
	{"Verify your NIN at https://portal.example.ng/verify/12345678901", "https://portal.example.ng/verify/12345678901"},
	{"VAT receipt: https://shop.example.com/orders/4501234567", "https://shop.example.com/orders/4501234567"},
	{"SSS https://member.example.ph/u/002848290315", "https://member.example.ph/u/002848290315"},
	{"사업자등록 https://biz.example.kr/company/1234567891", "https://biz.example.kr/company/1234567891"},
	{"see https://records.example.org/people/jane-doe/830714-6231-080", "https://records.example.org/people/jane-doe/830714-6231-080"},
	{"TIN 123456789@example.com", "123456789@example.com"},
	// urlRE runs to the end of the token.
	{`{"website":"https://example.ph","tin":"123-456-789-000"}`, `https://example.ph","tin":"123-456-789-000`},
}

// intlbPLZTownTexts end in a German postal code and town, which DEPostalCodeRecognizer
// covers in German requests. Elsewhere the lane finding stands.
var intlbPLZTownTexts = []string{
	"Vehicle registration: NE 68501 Lincoln",
	"사업자등록번호 123-45-67891 Seoul",
	"number plate CY 12345 Bellville",
}

// intlbPhoneTexts are phone numbers that no ID type may claim (ZAPhoneRecognizer may, as PHONE_NUMBER).
var intlbPhoneTexts = []string{
	"Call me on 082 555 12 34 tomorrow",
	"NIN office line +234 803 123 4567",
	"BRN desk +82 2 1234 5678",
	"TIN hotline +63 917 123 4567",
	"Tel +49 30 1234567, Fax 030 1234568",
	"SARS contact centre 0800 000 123",
}

var intlbLaneEntities = map[string]bool{
	"KR_BRN": true, "KR_FRN": true, "KR_DRIVER_LICENSE": true, "KR_PASSPORT": true,
	"NG_NIN": true, "NG_VEHICLE_REGISTRATION": true,
	"PH_PASSPORT": true, "PH_TIN": true, "PH_UMID": true,
	"ZA_ID_NUMBER": true, "ZA_PASSPORT": true, "ZA_INCOME_TAX_NUMBER": true,
	"ZA_VAT_NUMBER": true, "ZA_DRIVER_LICENSE": true, "ZA_COMPANY_REGISTRATION": true,
	"ZA_TRAFFIC_REGISTER_NUMBER": true, "ZA_LICENSE_PLATE": true,
}

func TestParityIntlB_EngineNegatives(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	for _, lang := range []string{"en", "de"} {
		for _, text := range intlbFPTexts {
			for _, f := range intlbAnalyze(t, eng, lang, text) {
				if intlbLaneEntities[f.EntityType] || f.RecognizerName == "ZAPhoneRecognizer" {
					t.Errorf("%s %q: KR/NG/PH/ZA finding %s %q (%s)", lang, text, f.EntityType, text[f.Start:f.End], f.RecognizerName)
				}
			}
		}
		texts := append(append([]string(nil), intlbPhoneTexts...), intlbEmbeddedTexts...)
		if lang == "de" {
			texts = append(texts, intlbPLZTownTexts...)
		}
		for _, text := range texts {
			for _, f := range intlbAnalyze(t, eng, lang, text) {
				if intlbLaneEntities[f.EntityType] {
					t.Errorf("%s %q: phone number claimed as %s %q (%s)", lang, text, f.EntityType, text[f.Start:f.End], f.RecognizerName)
				}
			}
		}
		for _, c := range intlbLinkTexts {
			for _, f := range intlbAnalyze(t, eng, lang, c.text) {
				if intlbLaneEntities[f.EntityType] && c.text[f.Start:f.End] != c.link {
					t.Errorf("%s %q: %s %q, want the whole link %q", lang, c.text, f.EntityType, c.text[f.Start:f.End], c.link)
				}
			}
		}
	}
}

// TestParityIntlB_NoLostCoverage: every byte the engine covers without these recognizers stays covered.
func TestParityIntlB_NoLostCoverage(t *testing.T) {
	full := anonde.DefaultAnalyzerEngine()
	base := anonde.DefaultAnalyzerEngine()
	for _, r := range intlbRecognizers() {
		base.Registry.Remove(r.Name())
	}
	texts := append([]string{
		"사업자등록번호: 123-45-67891, 외국인등록번호 900101-5123467",
		"Tel: +27 82 555 12 34. ID number 9501010147088",
		"NIN 05123456789; UMID 002848290315; TIN 123-456-789-000",
		"passport M48290317, passport A01234567, number plate ABC123GP",
		"registration number NHS 123 456 7890",
		"SARS tax number 0123456782, VAT 4123456784",
		"ID number 950101 0147 088 2 dependants; NIN numbers: 12345678901 98765432109",
		"UMID CRN 0028-4829031-5 7; TIN 123-456-789-0000; TIN: 123-456-789-0001 issued",
		"Tel: +27 82 555 12 34 +27 83 555 12 34",
	}, append(append(append(intlbFPTexts, intlbPhoneTexts...), intlbEmbeddedTexts...), intlbPLZTownTexts...)...)
	for _, c := range intlbLinkTexts {
		texts = append(texts, c.text)
	}
	for _, lang := range []string{"en", "de"} {
		for _, text := range texts {
			covered := make([]bool, len(text))
			for _, f := range intlbAnalyze(t, full, lang, text) {
				for i := f.Start; i < f.End; i++ {
					covered[i] = true
				}
			}
			for _, f := range intlbAnalyze(t, base, lang, text) {
				for i := f.Start; i < f.End; i++ {
					if !covered[i] {
						t.Errorf("%s %q: byte %d of base finding %s %q no longer covered", lang, text, i, f.EntityType, text[f.Start:f.End])
						break
					}
				}
			}
		}
	}
}

// TestParityIntlB_FarHangulLabelBoosted: a Hangul label inside the 48-character gate but past
// the engine's 80-byte boost window still lifts the score, so the finding beats a partial
// USZip match and passes a 0.5 threshold.
func TestParityIntlB_FarHangulLabelBoosted(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	const lead = "는 본인의 신분을 확인하기 위하여 아래와 같이 기재되어 있습니다: "
	for _, c := range []struct{ label, id, entity string }{
		{"사업자등록번호", "123-45-67890", "KR_BRN"},
		{"사업자등록번호", "123 45 67890", "KR_BRN"},
		{"운전면허번호", "11-20-123456-01", "KR_DRIVER_LICENSE"},
		{"외국인등록번호", "900101-5123467", "KR_FRN"},
	} {
		text := c.label + lead + c.id
		res, err := eng.Analyze(context.Background(), text, analyzer.AnalysisConfig{
			Language: "en", ScoreThreshold: 0.5, RemoveConflicts: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if f, ok := intlbFindingFor(res, text, c.id); !ok || f.EntityType != c.entity {
			t.Errorf("%q: want %s on %q at threshold 0.5, got %+v", text, c.entity, c.id, res)
		}
	}
}

// TestParityIntlB_MinifiedJSONLinear: a long minified JSON document with e-mails is one token,
// and the guard must not rescan it per finding.
func TestParityIntlB_MinifiedJSONLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 4000; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"id_number":"8307146231080","email":"jane@example.co.za"}`)
	}
	b.WriteString("]")
	text := b.String()
	r := recognizers.NewZAIDNumberRecognizer()
	start := time.Now()
	res, err := r.Analyze(context.Background(), text, nil, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 4000 {
		t.Fatalf("got %d ZA_ID_NUMBER findings, want 4000", len(res))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("%d bytes took %v", len(text), d)
	}
}
