package recognizers

import "regexp"

// Rentenversicherungsnummer. Source: § 147 Abs. 2 SGB VI, VKVV § 2 (check
// digit: § 2 Abs. 6). Gated by checksum, no context.
//
// Birth date is not validated: this accepts a superset of Presidio's matches.

var deIDsRVNRRE = regexp.MustCompile(`(\d{2})[ \x{00A0}\x{202F}]?(\d{6})[ \x{00A0}\x{202F}]?([A-Z])[ \x{00A0}\x{202F}]?(\d{3})`)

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

func deIDsFindRVNR(text string, _ deIDsQuery) []deIDsSpan {
	var out []deIDsSpan
	links := &linkSpans{text: text}
	for _, m := range deIDsRVNRRE.FindAllStringSubmatchIndex(text, -1) {
		if !deIDsIsolated(text, links, m[0], m[1]) {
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
