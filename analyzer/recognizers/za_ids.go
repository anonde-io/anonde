package recognizers

import (
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// South African identifiers. Context words are English and Afrikaans.
//
// Presidio ships its whole ZA set disabled by default. Here only
// ZA_ID_NUMBER runs on every document (a date, a citizenship digit and a Luhn
// check prove it); every other ZA recognizer keeps a match only next to one
// of its context words, which is anonde's D5 default for format-only and
// weak-checksum identifiers.

// NewZAIDNumberRecognizer detects South African identity numbers
// (ZA_ID_NUMBER): thirteen digits YYMMDD SSSS C A Z.
//
// Sources:
//   - Identification Regulations, reg. 3 (GN R.275, Government Gazette 21015,
//     1 April 2000), "identity number": digits 1-6 the date of birth, 7-10 a
//     sequence (0000-4999 female, 5000-9999 male), 11 citizenship, 12 the
//     index digit (8, or 9 once a day's numbers run out), 13 a control figure.
//   - SARS, PAYE Employer Reconciliation BRS (v17.0.2 and v25.2.0),
//     Appendix B §8.3 "ID number" check: the Luhn algorithm.
//   - OECD "South Africa - Information on TINs" (supplied by SARS): C is 0
//     (citizen), 1 (permanent resident) or 2 (refugee).
//
// Validation: a real calendar date, C in {0,1,2}, and the Luhn check over all
// thirteen digits. The index digit A is NOT checked: SARS accepts old
// non-barcoded and refugee ID numbers, where it may carry other values, and
// rejecting them would leak real IDs.
//
// Always on, score 1.0. A bare Luhn-valid 13-digit run is also a 1.0
// CREDIT_CARD finding (credit_card.go scores any Luhn-valid 13-19 digit run
// 1.0), so on a bare ZA ID the two tie exactly. SortResults puts a validated
// recognizer first on such a tie, so the label is ZA_ID_NUMBER; the span is
// identical either way, so nothing leaks. The
// printed "YYMMDD SSSS CAZ" grouping is new coverage that CREDIT_CARD does
// not match.
func NewZAIDNumberRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZAIDNumberRecognizer",
		"ZA_ID_NUMBER",
		[]string{"*"},
		[][2]any{
			// Bare, or printed in its YYMMDD SSSS CAZ groups.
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

// intlbValidZAID validates a normalized 13-digit ZA identity number: date,
// citizenship digit, and Luhn (the SARS BRS §8.3 procedure is Luhn: odd
// positions summed, even positions read as one number, doubled and
// digit-summed, check = (10 - total mod 10) mod 10).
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

// NewZAPassportRecognizer detects South African passport numbers
// (ZA_PASSPORT).
//
// Source: OECD "South Africa - Information on TINs" (supplied by SARS):
// tourist passports start "A0", maxi tourist passports "M0", official
// passports "E0". Diplomatic (D) and temporary (T) prefixes follow the
// Department of Home Affairs passport types as documented by Presidio's
// recognizer. The total length (letter + eight digits) is NOT confirmed by an
// authoritative source, so the recognizer is context-gated.
//
// Score 0.45 (0.8 boosted), below US_PASSPORT's boosted 0.85 on the shared
// [A-Z]\d{8} surface (so an existing US passport finding keeps its label) and
// above KR_PASSPORT's older form (0.75 boosted).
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
// Sources: SARS, PAYE Employer Reconciliation BRS v25.2.0, Appendix B
// "Number validations" §8.1: ten digits; individuals start 0, 1, 2 or 3,
// companies and trusts start 9; "Must pass modulus 10 test" (Luhn). The OECD
// "South Africa - Information on TINs" sheet confirms the length and leading
// digits.
//
// The Luhn check drops failures, but one random ten-digit run in twenty still
// passes the leading-digit and Luhn checks, so like US_NPI it also needs a
// context word nearby. Score 0.6 (0.95 boosted).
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

// NewZAVATNumberRecognizer detects SARS VAT registration numbers
// (ZA_VAT_NUMBER).
//
// Source: SARS "Guide for completing the VAT201 declaration" (effective
// 12 May 2025): "The VAT registration number is the 10-digit number allocated
// by SARS to a registered vendor." The leading 4 follows SARS's published
// examples; a check digit is NOT confirmed by SARS, so none is applied and the
// recognizer is context-gated. Score 0.5 (0.85 boosted).
//
// The gate words name the number ("VAT number", "VAT reg no", "SARS"); a bare
// "VAT" is not one, because it is on nearly every invoice and ten-digit
// numbers starting with 4 are common purchase-order numbers (SAP 45xxxxxxxx).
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
// (ZA_DRIVER_LICENSE) as printed on the eNaTIS card licence.
//
// No authoritative source for the format was reachable (RTMC / eNaTIS do not
// publish it). The surface follows Presidio's recognizer, which cites the
// community card-barcode specification (ugommirikwe/sa-license-decoder,
// SPEC.md): six to ten digits followed by two to five letters or digits, ten
// to fourteen characters, at least one letter. Context-gated on driving
// words only (a bare "license number" is as often a software key); score 0.45
// (0.8 boosted).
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

// NewZACompanyRegistrationRecognizer detects CIPC company registration
// numbers (ZA_COMPANY_REGISTRATION).
//
// Source: Companies Act 61 of 1973, Notice 1762 "New numbers": YYYY/NNNNNN/NN,
// the year of incorporation in full, a six-digit sequence and a two-digit
// enterprise-type suffix (07 for a private company: YYYY/NNNNNN/07). Close
// corporations carry a "CK" prefix (CK YYYY/NNNNNN/23); pre-2000 numbers may
// carry a regional letter prefix. The suffix list is from secondary sources
// only, so the suffix is not validated.
//
// Format-only, context-gated; score 0.5 (0.85 boosted). The context list
// includes the company-form words a registration number is printed next to
// ("(Pty) Ltd", "NPC", "CC"), because the YYYY/NNNNNN/NN surface itself is
// distinctive.
func NewZACompanyRegistrationRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"ZACompanyRegistrationRecognizer",
		"ZA_COMPANY_REGISTRATION",
		[]string{"*"},
		[][2]any{
			// Modern, with an optional CK or regional prefix.
			{`\b(?:(?:CK|NR|[BEKMNTW]) ?)?(?:18|19|20)\d{2}/\d{6}/\d{2}\b`, 0.5},
			// Older two-part form with a regional prefix: K1998/012345.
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

// NewZATrafficRegisterNumberRecognizer detects eNaTIS traffic register
// numbers (ZA_TRAFFIC_REGISTER_NUMBER).
//
// Source: gov.za "Apply for a traffic register number": a TRN is "the main
// identification number accepted for road traffic transactions on the
// eNaTIS for foreigners and organisations". Its length is NOT confirmed by an
// authoritative source; the thirteen-digit surface follows Presidio's
// recognizer. A thirteen-digit run that is a valid ZA identity number is left
// to ZA_ID_NUMBER.
//
// Context-gated, score 0.6 (0.95 boosted). That beats the Romanian CNP
// shape recognizer's unvalidated 0.85 "ID" on a bare 13-digit run when the
// text says "traffic register number"; a checksum-proven 1.0 finding
// (KR_RRN, CREDIT_CARD) on the same digits still wins.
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
// Sources: provincial formats as documented on Wikipedia "Vehicle
// registration plates of South Africa" (no gazetted national format exists;
// each province registers its own); KwaZulu-Natal's "ZN" scheme from
// 1 December 2023 per SAnews (government news agency). Shapes covered:
//
//	LL NN LL GP / LL NN LL ZN        Gauteng current, KZN from 2023
//	LLL NNN GP|EC|MP|NC|FS|NW|L|LP   Gauteng legacy and the suffix provinces
//	CA 123-456, CY 12345             Western Cape town codes (C + 1-2 letters)
//	ND 123-456                       KwaZulu-Natal town codes (N + 1-2 letters)
//	015 SBZ EC                       Eastern Cape numeric-prefix form
//
// Personalised plates (free text plus a province suffix) are not covered:
// with "GP" a suffix, "NHS GP" would match.
//
// Format-only, context-gated; score 0.5 (0.85 boosted). That beats the
// Nigerian plate recognizer (0.8 boosted) on "ABC 123 GP"-shaped text, which
// both match. The town-code forms require at least three digits, and no
// form may be followed by another digit group (intlbGuarded: so
// "NHS 123 456 7890" is not read as plate "NHS 123 456"). Town codes that are
// also ISO 4217 currency codes are skipped, so a price such as "CAD 450" next
// to "registration fee" is not a plate.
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
		// Town-code forms: three to six digits, or two groups of three
		// ("CA 123-456"). Not "CA 12" (any two-letter word and a small
		// number), and not an ISO 4217 currency code and an amount
		// ("CHF 1 250", "NGN 150 000", "CAD 450").
		intlbTier(r, [][2]any{
			{`\b[CN][A-Z]{1,2} ?(?:\d{3}[ \-]\d{3}|\d{3,6})\b`, 0.5},
		}, nil, func(s string) (bool, float64) {
			return !intlbCurrencyCodes[strings.TrimRight(s[:3], " 0123456789")], 0
		}, true),
	}
	return intlbGuarded{r}
}

// intlbCurrencyCodes are the ISO 4217 alphabetic codes (current list, plus
// the fund codes) that a C- or N-prefixed plate town code could collide
// with. Source: ISO 4217 list one, as published by SIX (the maintenance
// agency). CNH (offshore renminbi) is not an ISO code but is the market's
// quote for it, so it is listed too.
var intlbCurrencyCodes = map[string]bool{
	"CAD": true, "CDF": true, "CHE": true, "CHF": true, "CHW": true,
	"CLF": true, "CLP": true, "CNY": true, "COP": true, "COU": true,
	"CRC": true, "CUC": true, "CUP": true, "CVE": true, "CZK": true,
	"NAD": true, "NGN": true, "NIO": true, "NOK": true, "NPR": true,
	"NZD": true, "CNH": true,
}
