package recognizers

import "regexp"

// NewSEPersonnummerRecognizer detects the Swedish personal identity number
// (personnummer) and coordination number (samordningsnummer), both emitted
// as SE_PERSONNUMMER.
//
// Format source: Skatteverket, "Personnummer", SKV 704 edition 8, and
// folkbokföringslagen (1991:481) 18 §. The number is the birth date as six
// digits (YYMMDD), a three-digit birth number, and a check digit. A hyphen
// separates date and birth number, replaced by a plus sign in the year the
// holder turns 100. The check digit is computed over the nine digits by
// multiplying alternately by 2 and 1 (starting with 2), adding the digits of
// the products, and subtracting the units digit of the sum from 10 (a
// remainder of 10 gives 0); SKV 704's worked example is 640823-323 → 4. That
// is the Luhn algorithm over the ten digits (luhn in credit_card.go). A
// samordningsnummer is built the same way with 60 added to the birth day
// (SKV 704; Skatteverket, "Samordningsnummer"). The twelve-digit form adds
// the century in front (YYYYMMDD-NNNC).
//
// Validation: Luhn over the last ten digits, plus a real calendar date
// (month 1-12, day within the month, Feb 29 only in a leap year when the
// century is written; day 61-91 for a samordningsnummer).
//
// Gating, per surface:
//   - written with its separator (YYMMDD-NNNC, YYMMDD+NNNC, YYYYMMDD-NNNC):
//     context-free when the request language is Swedish ("sv", as Presidio
//     scopes its recognizer), gated otherwise. Date-stamped references and
//     timestamps ("Order 231205-0004", "20231205-0830") pass the date check
//     by construction, so only Luhn filters them: one in ten would be
//     flagged in text that is not Swedish. A hyphen joining the number to a
//     word in front ("INV-231205-0004") always rejects it (intlaIsolated).
//   - bare ten or twelve digits: gated. Swedish mobile numbers (07x...) are
//     ten digits whose leading pairs often read as a valid date, and Luhn
//     passes one in ten of them.
func NewSEPersonnummerRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "SEPersonnummerRecognizer",
		entity: "SE_PERSONNUMMER",
		patterns: []intlaPattern{
			// Separated: YYYYMMDD-NNNC or YYMMDD[-+]NNNC. The twelve-digit
			// alternative comes first so leftmost-first matching takes the
			// whole number.
			{
				re:           regexp.MustCompile(`\b(?:(?:18|19|20)\d{6}-|\d{6}[-+])\d{4}\b`),
				score:        intlaSEPnrSeparatedScore,
				freeIn:       []string{"sv"},
				contextScore: intlaSEPnrContextScore,
			},
			// Bare twelve or ten digits: gated.
			{re: regexp.MustCompile(`\b(?:(?:18|19|20)\d{10}|\d{10})\b`), contextScore: intlaSEPnrContextScore},
		},
		keywords: []string{
			"personnummer", "personnumret", "personnr", "pers.nr", "pers. nr",
			"samordningsnummer", "samordningsnumret",
			"födelsenummer", "personal identity number", "swedish id",
			"swedish personal", "personal number",
		},
		// Not "PNR": in capitals it is also the Indian Railways ten-digit
		// booking number and the airline passenger record.
		acronyms:  []string{"Pnr", "pnr"},
		normalize: intlaDigits,
		validate:  intlaValidSEPersonnummer,
	}
}

// SE_PERSONNUMMER scores (final, see intlaRecognizer). The context-free
// separated form sits below PhoneRecognizer's 0.75 so a wider phone finding
// that happens to contain the shape is never displaced by it.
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
		// Without the century, 19YY and 20YY are leap years together
		// (YY divisible by 4) except YY = 00, where 2000 was and 1900 was
		// not; reading the year as 20YY accepts Feb 29 in exactly those
		// years, erring towards accepting 000229.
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
