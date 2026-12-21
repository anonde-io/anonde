package recognizers

import "regexp"

// Rentenversicherungsnummer (Versicherungsnummer of the statutory pension
// insurance; the "Sozialversicherungsnummer" on the Sozialversicherungsausweis).
//
// Source: § 147 Abs. 2 SGB VI and VKVV § 2,
// https://www.gesetze-im-internet.de/vkvv/__2.html
//
//   - digits 1-2: Bereichsnummer of the issuing carrier (§ 2 Abs. 2)
//   - digits 3-8: birth day, month and two-digit year (§ 2 Abs. 3)
//   - position 9: first letter of the birth surname (§ 2 Abs. 4)
//   - digits 10-11: serial number (§ 2 Abs. 5)
//   - digit 12: check digit (§ 2 Abs. 6): the letter becomes its two-digit
//     position in the alphabet, the twelve digits are multiplied by 2, 1, 2,
//     5, 7, 1, 2, 1, 2, 1, 2, 1, the digit sums of the products are added,
//     and the remainder of the sum divided by 10 is the check digit.
//
// The birth date is not validated. VKVV § 2 Abs. 3 and 5 leave numbers for
// unproven birth dates and exhausted serial numbers to rules of the carriers
// that this file cannot source, and the German Wikipedia article on the
// Versicherungsnummer reports birth-day values above 31 for the latter.
// Presidio's DeSocialSecurityRecognizer accepts only birth days 01-31 or
// 51-81 and months 01-12; VKVV § 2 does not state that restriction, so this
// recognizer accepts every digit pair (a superset of Presidio's matches).
//
// Gating: checksum, no context needed. A failing checksum drops the match.
// Accepted surfaces: twelve characters without spaces ("65170892W538",
// synthetic), and the grouping printed on the Sozialversicherungsausweis,
// "65 170892 W 538", with single spaces.

var deIDsRVNRRE = regexp.MustCompile(`(\d{2}) ?(\d{6}) ?([A-Z]) ?(\d{3})`)

var deIDsRVNRContext = deIDsContext{
	words: []string{"rvnr", "svnr", "sv-nr", "sv nr", "sv-nummer", "social security", "social insurance number", "pension insurance number", "rentenversicherungsnummer", "sozialversicherungsnummer"},
	stems: []string{"rentenversicherung", "sozialversicherung", "versicherungsnummer"},
}

// deIDsRVNRValid checks VKVV § 2 Abs. 6 on a separator-free number.
func deIDsRVNRValid(s string) bool {
	if len(s) != 12 || !digitsOnly(s[:8]) || s[8] < 'A' || s[8] > 'Z' || !digitsOnly(s[9:]) {
		return false
	}
	letter := int(s[8]-'A') + 1
	var digits [12]int
	for i := 0; i < 8; i++ {
		digits[i] = int(s[i] - '0')
	}
	digits[8], digits[9] = letter/10, letter%10
	digits[10], digits[11] = int(s[9]-'0'), int(s[10]-'0')
	weights := [12]int{2, 1, 2, 5, 7, 1, 2, 1, 2, 1, 2, 1}
	sum := 0
	for i, d := range digits {
		p := d * weights[i]
		sum += p/10 + p%10
	}
	return sum%10 == int(s[11]-'0')
}

func deIDsFindRVNR(text string) []deIDsSpan {
	var out []deIDsSpan
	urls := deIDsURLs(text)
	for _, m := range deIDsRVNRRE.FindAllStringSubmatchIndex(text, -1) {
		if !deIDsIsolated(text, urls, m[0], m[1]) {
			continue
		}
		n := text[m[2]:m[3]] + text[m[4]:m[5]] + text[m[6]:m[7]] + text[m[8]:m[9]]
		if deIDsRVNRValid(n) {
			out = append(out, deIDsSpan{m[0], m[1], deIDsScoreValidated})
		}
	}
	return out
}

// NewDESocialSecurityRecognizer detects the Rentenversicherungsnummer
// (DE_SOCIAL_SECURITY). Checksum-validated, so it runs without context.
func NewDESocialSecurityRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DESocialSecurityRecognizer",
		entity: "DE_SOCIAL_SECURITY",
		ctx:    deIDsRVNRContext,
		find:   deIDsFindRVNR,
	}
}
