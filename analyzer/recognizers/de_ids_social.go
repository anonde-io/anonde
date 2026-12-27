package recognizers

import "regexp"

// Rentenversicherungsnummer (pension insurance number).
//
// Source: § 147 Abs. 2 SGB VI and VKVV § 2: carrier code, birth date (six
// digits), first letter of the birth surname, serial, check digit (§ 2 Abs. 6;
// the letter becomes its two-digit alphabet position, weights 2, 1, 2, 5, 7,
// 1, 2, 1, 2, 1, 2, 1, digit sums added, modulo 10).
//
// The birth date is not validated: VKVV § 2 leaves unproven dates and
// exhausted serials to carrier rules this file cannot source. Presidio
// restricts days to 01-31 / 51-81 and months to 01-12; VKVV does not, so this
// accepts a superset of Presidio's matches.
//
// Gating: checksum, no context. Surfaces: "65170892W538" or the printed
// grouping "65 170892 W 538".

var deIDsRVNRRE = regexp.MustCompile(`(\d{2}) ?(\d{6}) ?([A-Z]) ?(\d{3})`)

var deIDsRVNRContext = deIDsContext{
	words: []string{"rvnr", "svnr", "sv-nr", "sv nr", "sv-nummer", "social security", "social insurance number", "pension insurance number", "rentenversicherungsnummer", "sozialversicherungsnummer"},
	stems: []string{"rentenversicherung", "sozialversicherung", "versicherungsnummer"},
}

// deIDsRVNRValid checks the VKVV § 2 Abs. 6 check digit of a 12-character number.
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
// (DE_SOCIAL_SECURITY). Checksum-validated, so it needs no context.
func NewDESocialSecurityRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DESocialSecurityRecognizer",
		entity: "DE_SOCIAL_SECURITY",
		ctx:    deIDsRVNRContext,
		find:   deIDsFindRVNR,
	}
}
