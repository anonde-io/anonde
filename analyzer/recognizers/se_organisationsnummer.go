package recognizers

import "regexp"

// NewSEOrganisationsnummerRecognizer detects the Swedish organisation number
// of legal entities, emitted as SE_ORGANISATIONSNUMMER.
//
// Format: Skatteverket SKV 709, ten digits with a Luhn check digit and a third
// digit of at least 2 (a personnummer has 0 or 1).
// Gated: Luhn plus that rule still passes about 1 in 12 random numbers.
func NewSEOrganisationsnummerRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "SEOrganisationsnummerRecognizer",
		entity: "SE_ORGANISATIONSNUMMER",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`\b\d{6}-?\d{4}\b`), contextScore: intlaSEOrgnrScore},
		},
		keywords: []string{
			"organisationsnummer", "organisationsnumret", "org.nr", "org. nr", "orgnr", "org nr",
			"org.-nr", "organisation number", "organization number",
			"företagsnummer", "corporate identity number",
		},
		normalize: intlaDigits,
		validate: func(s string) bool {
			return len(s) == 10 && s[2] >= '2' && luhn(s)
		},
	}
}

// intlaSEOrgnrScore is the SE_ORGANISATIONSNUMMER score (final, see
// intlaRecognizer).
const intlaSEOrgnrScore = 0.85
