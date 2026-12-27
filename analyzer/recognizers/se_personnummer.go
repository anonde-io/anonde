package recognizers

import "regexp"

// NewSEPersonnummerRecognizer detects the Swedish personnummer and
// samordningsnummer, both emitted as SE_PERSONNUMMER.
//
// Format: Skatteverket SKV 704. YYMMDD, a hyphen (plus sign from age 100), a
// three-digit birth number and a Luhn check digit over the ten digits; a
// samordningsnummer adds 60 to the birth day. The twelve-digit form prefixes
// the century. Validation also requires a real calendar date.
//
// Gating: the separator-written form is context-free only under language "sv"
// (as Presidio scopes it); elsewhere date-stamped references ("Order
// 231205-0004") pass the date check and need a keyword. Bare digit runs are
// always gated: Swedish mobile numbers often read as a valid date.
func NewSEPersonnummerRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "SEPersonnummerRecognizer",
		entity: "SE_PERSONNUMMER",
		patterns: []intlaPattern{
			// The twelve-digit alternative comes first so leftmost-first
			// matching takes the whole number.
			{
				re:           regexp.MustCompile(`\b(?:(?:18|19|20)\d{6}-|\d{6}[-+])\d{4}\b`),
				score:        intlaSEPnrSeparatedScore,
				freeIn:       []string{"sv"},
				contextScore: intlaSEPnrContextScore,
			},
			{re: regexp.MustCompile(`\b(?:(?:18|19|20)\d{10}|\d{10})\b`), contextScore: intlaSEPnrContextScore},
		},
		keywords: []string{
			"personnummer", "personnumret", "personnr", "pers.nr", "pers. nr",
			"samordningsnummer", "samordningsnumret",
			"födelsenummer", "personal identity number", "swedish id",
			"swedish personal", "personal number",
		},
		// Not "PNR": in capitals it is also a railway booking number.
		acronyms:  []string{"Pnr", "pnr"},
		normalize: intlaDigits,
		validate:  intlaValidSEPersonnummer,
	}
}

// SE_PERSONNUMMER scores (final, see intlaRecognizer). The context-free form
// stays below PhoneRecognizer's 0.75 so it never displaces a wider phone finding.
const (
	intlaSEPnrSeparatedScore = 0.6
	intlaSEPnrContextScore   = 0.9
)

// intlaValidSEPersonnummer validates the digits of a 10- or 12-digit
// personnummer / samordningsnummer.
func intlaValidSEPersonnummer(d string) bool {
	var year, yy int
	centuryKnown := false
	switch len(d) {
	case 10:
		yy = intlaAtoi(d[0:2])
	case 12:
		year = intlaAtoi(d[0:4])
		centuryKnown = true
		d = d[2:]
	default:
		return false
	}
	month := intlaAtoi(d[2:4])
	day := intlaAtoi(d[4:6])
	if day > 60 {
		day -= 60 // samordningsnummer
	}
	if !centuryKnown {
		// Century unknown: 20YY differs from 19YY only for 000229, which is accepted.
		year = 2000 + yy
	}
	if !intlaValidDate(year, month, day) {
		return false
	}
	return luhn(d)
}

// intlaValidDate reports whether (year, month, day) is a real calendar date.
func intlaValidDate(year, month, day int) bool {
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
	if month == 2 && (year%4 == 0 && (year%100 != 0 || year%400 == 0)) {
		days = 29
	}
	return day <= days
}

// intlaAtoi parses a short run of ASCII digits; callers pass digits only.
func intlaAtoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}
