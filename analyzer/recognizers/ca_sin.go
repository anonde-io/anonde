package recognizers

import "regexp"

// NewCASINRecognizer detects the Canadian Social Insurance Number (CA_SIN).
//
// Format sources:
//   - Canada Revenue Agency, "SIN" validation sheet for information-return
//     filers (cra-arc.gc.ca/eservices/magmedia/sin-e.pdf, archived by
//     Library and Archives Canada, 2006 snapshot): nine digits, the ninth a
//     mod-10 check digit computed by doubling every second digit, adding the
//     digits of the products and subtracting from the next multiple of ten.
//     That is the Luhn algorithm (luhn in credit_card.go).
//   - CRA T619 XML specifications (canada.ca, current): the SIN field is
//     "9 numeric".
//   - ESDC, "Social Insurance Number for temporary residents" (canada.ca):
//     a SIN starting with 9 is issued to temporary residents.
//
// The first digit 8 is excluded: that series is the CRA Business Number,
// which identifies a business, not a person. 0 is accepted, unlike
// Presidio's ca_sin_recognizer.py: the 0 series is CRA-assigned individual
// and temporary tax numbers, which identify a person just as a SIN does.
// Written as nine digits, or as three groups of three joined by a space or a
// hyphen.
//
// Gated: Luhn passes one random nine-digit number in ten, and nine-digit runs
// are everywhere (order numbers, AU TFN/ACN, Spanish phone numbers written
// 3-3-3). "SIN" and "NAS" count only in capitals so the Spanish "sin"
// ("without") and Portuguese "nas" do not open the gate.
func NewCASINRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "CASINRecognizer",
		entity: "CA_SIN",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`\b[0-79]\d{2}(?:\d{6}|-\d{3}-\d{3}| \d{3} \d{3})\b`), contextScore: intlaCASINScore},
		},
		// Keywords match as word prefixes, so no lower-case "sin ..." phrase
		// is listed: "sin no" would open the gate on the Spanish "sin novedad".
		keywords: []string{
			"social insurance",
			"assurance sociale", // numéro d'assurance sociale
			"numéro d'assurance", "numéro d’assurance",
		},
		acronyms:  []string{"SIN", "NAS", "S.I.N."},
		normalize: intlaDigits,
		validate: func(s string) bool {
			return len(s) == 9 && s[0] != '8' && luhn(s)
		},
	}
}

// intlaCASINScore is the CA_SIN score. It stays below 1.0 so that a nine-digit
// span that also passes AU TFN or AU ACN (both 1.0 when valid) resolves to
// the existing recognizer deterministically instead of on an exact tie.
const intlaCASINScore = 0.9
