package recognizers

import (
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// South African identifiers. Context words are English and Afrikaans. Only
// ZA_ID_NUMBER runs context-free (date, citizenship digit and Luhn prove it);
// the others keep a match only next to a context word.

// NewZAIDNumberRecognizer detects South African identity numbers
// (ZA_ID_NUMBER): thirteen digits YYMMDD SSSS C A Z.
//
// Sources: Identification Regulations reg. 3 (GN R.275, 2000) for the layout;
// SARS PAYE Employer Reconciliation BRS Appendix B 8.3 for the Luhn check;
// OECD "South Africa - Information on TINs" for C in {0,1,2}.
//
// The index digit A is not checked: SARS accepts old and refugee IDs where it
// may differ, and rejecting them would leak real IDs.
//
// A bare ID ties a 1.0 CREDIT_CARD finding; SortResults puts the validated
// recognizer first, and the span is identical either way.
func NewZAIDNumberRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZAIDNumberRecognizer",
		"ZA_ID_NUMBER",
		[]string{"*"},
		[][2]any{
			{`\b\d{6}[ \-]?\d{4}[ \-]?\d{3}\b`, 0.5},
		},
		[]string{
			"id number", "identity number", "id no", "south african id",
			"rsa id", "sa id", "smart id", "green id book", "national id",
			"id-nommer", "identiteitsnommer", "identiteitsdokument",
		},
	)
	r.Normalize = intlbDigits
	r.Validate = func(s string) (bool, float64) {
		if intlbValidZAID(s) {
			return true, 1.0
		}
		return false, 0
	}
	return intlbGuarded{intlbSingle(r)}
}

// intlbValidZAID validates a 13-digit ZA identity number: date, citizenship digit and Luhn.
func intlbValidZAID(s string) bool {
	if len(s) != 13 || !digitsOnly(s) {
		return false
	}
	if !intlbValidDate(intlbAtoi2(s, 0), intlbAtoi2(s, 2), intlbAtoi2(s, 4)) {
		return false
	}
	if s[10] < '0' || s[10] > '2' {
		return false
	}
	return luhn(s)
}

// NewZAPassportRecognizer detects South African passport numbers (ZA_PASSPORT).
//
// Source: OECD "South Africa - Information on TINs": prefixes A0, M0, E0; D and
// T follow Presidio. The length is unconfirmed, so it is context-gated and
// scored below US_PASSPORT on the shared [A-Z]\d{8} surface.
func NewZAPassportRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZAPassportRecognizer",
		"ZA_PASSPORT",
		[]string{"*"},
		[][2]any{{`\b[ADEMT]\d{8}\b`, 0.45}},
		[]string{
			"passport", "passport number", "passport no", "travel document",
			"south african passport", "rsa passport", "dha",
			"paspoort", "paspoortnommer",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZAIncomeTaxNumberRecognizer detects SARS income tax reference numbers
// (ZA_INCOME_TAX_NUMBER).
//
// Source: SARS PAYE Employer Reconciliation BRS Appendix B 8.1: ten digits
// starting 0-3 or 9, Luhn. One random run in twenty still passes, so like
// US_NPI it also needs a context word.
func NewZAIncomeTaxNumberRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZAIncomeTaxNumberRecognizer",
		"ZA_INCOME_TAX_NUMBER",
		[]string{"*"},
		[][2]any{{`\b[01239]\d{9}\b`, 0.6}},
		[]string{
			"sars", "tax reference", "tax reference number", "income tax",
			"income tax number", "tax number", "tax no", "tax ref", "itr12",
			"taxpayer", "tax registration",
			"belastingnommer", "inkomstebelasting", "belastingverwysingsnommer",
		},
	)
	r.Validate = func(s string) (bool, float64) {
		if len(s) == 10 && luhn(s) {
			return true, 0.6
		}
		return false, 0
	}
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZAVATNumberRecognizer detects SARS VAT registration numbers (ZA_VAT_NUMBER).
//
// Source: SARS VAT201 guide: ten digits, leading 4 per SARS examples; no check
// digit is confirmed. A bare "VAT" is not a gate word, because ten-digit
// purchase-order numbers starting with 4 are common.
func NewZAVATNumberRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZAVATNumberRecognizer",
		"ZA_VAT_NUMBER",
		[]string{"*"},
		[][2]any{{`\b4\d{9}\b`, 0.5}},
		[]string{
			"vat number", "vat no", "vat reg", "vat registration",
			"vat registration number", "vat vendor", "sars",
			"btw-nommer", "btw nommer", "btw-registrasienommer",
			"btw registrasienommer",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZADriverLicenseRecognizer detects South African driving licence numbers
// (ZA_DRIVER_LICENSE).
//
// No authoritative format was reachable; the surface follows Presidio, which
// cites ugommirikwe/sa-license-decoder SPEC.md. Gated on driving words only,
// since a bare "license number" is often a software key.
func NewZADriverLicenseRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZADriverLicenseRecognizer",
		"ZA_DRIVER_LICENSE",
		[]string{"*"},
		[][2]any{{`\b\d{6,10}[A-Z0-9]{2,5}\b`, 0.45}},
		[]string{
			"driving licence", "driving license", "driver's licence",
			"driver's license", "drivers licence", "drivers license",
			"driving licence number", "driving license number",
			"enatis", "natis",
			"rybewys", "bestuurslisensie",
		},
	)
	r.Validate = func(s string) (bool, float64) {
		if len(s) < 10 || len(s) > 14 {
			return false, 0
		}
		return strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"), 0
	}
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZACompanyRegistrationRecognizer detects CIPC company registration numbers
// (ZA_COMPANY_REGISTRATION).
//
// Source: Companies Act 61 of 1973, Notice 1762: YYYY/NNNNNN/NN, with an
// optional CK or regional prefix. The suffix list is from secondary sources,
// so the suffix is not validated.
func NewZACompanyRegistrationRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZACompanyRegistrationRecognizer",
		"ZA_COMPANY_REGISTRATION",
		[]string{"*"},
		[][2]any{
			{`\b(?:(?:CK|NR|[BEKMNTW]) ?)?(?:18|19|20)\d{2}/\d{6}/\d{2}\b`, 0.5},
			// Older two-part form: K1998/012345.
			{`\b(?:CK|NR|[BEKMNTW])(?:18|19|20)\d{2}/\d{6}\b`, 0.5},
		},
		[]string{
			"cipc", "company registration", "company registration number",
			"registration number", "registration no", "reg no", "reg. no",
			"company reg", "enterprise number", "close corporation",
			"pty", "ltd", "npc", "cc", "inc",
			"registrasienommer", "maatskappy", "beslote korporasie",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZATrafficRegisterNumberRecognizer detects eNaTIS traffic register numbers
// (ZA_TRAFFIC_REGISTER_NUMBER).
//
// Source: gov.za "Apply for a traffic register number". The thirteen-digit
// length follows Presidio and is unconfirmed. A valid ZA identity number is
// left to ZA_ID_NUMBER.
func NewZATrafficRegisterNumberRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZATrafficRegisterNumberRecognizer",
		"ZA_TRAFFIC_REGISTER_NUMBER",
		[]string{"*"},
		[][2]any{{`\b\d{13}\b`, 0.6}},
		[]string{
			"traffic register", "traffic register number", "trn",
			"enatis", "natis", "verkeersregister", "verkeersregisternommer",
		},
	)
	r.Validate = func(s string) (bool, float64) {
		if len(s) == 13 && !intlbValidZAID(s) {
			return true, 0
		}
		return false, 0
	}
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewZALicensePlateRecognizer detects South African vehicle licence plates
// (ZA_LICENSE_PLATE).
//
// Sources: Wikipedia "Vehicle registration plates of South Africa" (each
// province registers its own format); SAnews for KwaZulu-Natal "ZN" (2023).
//
//	LL NN LL GP / LL NN LL ZN        Gauteng current, KZN from 2023
//	LLL NNN GP|EC|MP|NC|FS|NW|L|LP   Gauteng legacy and the suffix provinces
//	CA 123-456, CY 12345             Western Cape town codes (C + 1-2 letters)
//	ND 123-456                       KwaZulu-Natal town codes (N + 1-2 letters)
//	015 SBZ EC                       Eastern Cape numeric-prefix form
//
// Personalised plates are not covered ("NHS GP" would match). Town codes that
// are also ISO 4217 currency codes are skipped, so "CAD 450" is not a plate.
func NewZALicensePlateRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "ZALicensePlateRecognizer",
		entity:    "ZA_LICENSE_PLATE",
		languages: []string{"*"},
		context: []string{
			"licence plate", "license plate", "number plate", "plate number",
			"plate", "registration number", "registration no", "vehicle registration",
			"reg no", "registration mark", "natis", "enatis",
			"nommerplaat", "registrasienommer", "voertuig",
		},
	}
	const suffix = `(?:GP|ZN|WP|EC|MP|NC|FS|NW|LP|L)`
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{
			{`\b[A-Z]{2,3} ?\d{2,3} ?(?:[A-Z]{2} ?)?` + suffix + `\b`, 0.5},
			{`\b\d{2,3} ?[A-Z]{2,3} ?EC\b`, 0.5},
		}, nil, nil, true),
		// Town codes need three or more digits, so "CA 12" is not a plate.
		intlbTier(r, [][2]any{
			{`\b[CN][A-Z]{1,2} ?(?:\d{3}[ \-]\d{3}|\d{3,6})\b`, 0.5},
		}, nil, func(s string) (bool, float64) {
			return !intlbCurrencyCodes[strings.TrimRight(s[:3], " 0123456789")], 0
		}, true),
	}
	return intlbGuarded{r}
}

// intlbCurrencyCodes are ISO 4217 codes (SIX list one) that a C- or N-prefixed plate town
// code could collide with. CNH is the market quote for offshore renminbi.
var intlbCurrencyCodes = map[string]bool{
	"CAD": true, "CDF": true, "CHE": true, "CHF": true, "CHW": true,
	"CLF": true, "CLP": true, "CNY": true, "COP": true, "COU": true,
	"CRC": true, "CUC": true, "CUP": true, "CVE": true, "CZK": true,
	"NAD": true, "NGN": true, "NIO": true, "NOK": true, "NPR": true,
	"NZD": true, "CNH": true,
}
