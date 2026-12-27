package recognizers

import "regexp"

// NewINGSTINRecognizer detects the Indian GSTIN, emitted as IN_GSTIN.
//
// Format: fifteen characters: state code, the holder's PAN, an entity code
// (1-9 then A-Z), the letter Z, and a Luhn mod 36 check character
// (intlaGSTINCheck, from python-stdnum's stdnum/in_/gstin.py; Presidio checks
// the structure only). States 01-38 and 97 are accepted; 99 (non-resident
// providers) carries no PAN.
//
// Gated: no issuing-authority text for the structure or check was reachable,
// so a label such as "GSTIN" is required.
func NewINGSTINRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "INGSTINRecognizer",
		entity: "IN_GSTIN",
		patterns: []intlaPattern{
			{
				re:           regexp.MustCompile(`(?i)\b(?:0[1-9]|[12]\d|3[0-8]|97)[A-Z]{5}\d{4}[A-Z][1-9A-Z]Z[0-9A-Z]\b`),
				contextScore: intlaGSTINScore,
			},
		},
		keywords: []string{
			"gstin", "gst", "goods and services tax", "gstn",
			"tax identification", "tax id",
		},
		normalize: intlaAlnumUpper,
		validate: func(s string) bool {
			return len(s) == 15 && intlaGSTINCheck(s[:14]) == s[14]
		},
	}
}

// intlaGSTINScore is the IN_GSTIN score (final, see intlaRecognizer).
const intlaGSTINScore = 0.95

const intlaBase36 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// intlaGSTINCheck computes the GSTIN check character over the first fourteen
// characters (Luhn mod 36). Returns 0 on a character outside 0-9A-Z.
func intlaGSTINCheck(payload string) byte {
	sum := 0
	for i := 0; i < len(payload); i++ {
		v := intlaBase36Value(payload[len(payload)-1-i])
		if v < 0 {
			return 0
		}
		if i%2 == 0 {
			v *= 2
		}
		sum += v/36 + v%36
	}
	return intlaBase36[(36-sum%36)%36]
}

func intlaBase36Value(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return -1
}
