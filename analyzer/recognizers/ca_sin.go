package recognizers

import "regexp"

// NewCASINRecognizer detects the Canadian Social Insurance Number (CA_SIN).
//
// Format: nine digits with a Luhn check digit (CRA); a leading 8 is a Business
// Number. A leading 0 is accepted, unlike Presidio: it is CRA-assigned to people.
// Gated: Luhn passes one in ten. "SIN"/"NAS" count only in capitals.
func NewCASINRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "CASINRecognizer",
		entity: "CA_SIN",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`\b[0-79]\d{2}(?:\d{6}|-\d{3}-\d{3}| \d{3} \d{3})\b`), contextScore: intlaCASINScore},
		},
		// No lower-case "sin ..." phrase: it would open the gate on "sin novedad".
		keywords: []string{
			"social insurance",
			"assurance sociale",
			"numéro d'assurance", "numéro d’assurance",
		},
		acronyms:  []string{"SIN", "NAS", "S.I.N."},
		normalize: intlaDigits,
		validate: func(s string) bool {
			return len(s) == 9 && s[0] != '8' && luhn(s)
		},
	}
}

// intlaCASINScore is the CA_SIN score. Below 1.0 so a nine-digit span that also
// passes AU TFN or ACN (1.0) resolves deterministically, not on a tie.
const intlaCASINScore = 0.9
