package recognizers

import "regexp"

// NewSEOrganisationsnummerRecognizer detects the Swedish organisation number
// (organisationsnummer) of legal entities, emitted as SE_ORGANISATIONSNUMMER.
//
// Format source: Skatteverket, "Organisationsnummer", SKV 709 edition 8, and
// lag (1974:174) om identitetsbeteckning för juridiska personer m.fl. Ten
// digits written G00000-000K: a group number, ordering digits, and a check
// digit last. "Den tredje siffran är alltid lägst en tvåa" (the third digit is
// always at least 2) so it cannot be mistaken for a personnummer, whose third
// digit is the tens of the birth month (0 or 1). The check digit is the
// personnummer check digit of SKV 704, i.e. Luhn over the ten digits.
//
// Gated: Luhn plus the third-digit rule passes about one random ten-digit
// number in twelve, on a shape ("123456-7890") that phone numbers with an
// extension and order numbers also take.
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
