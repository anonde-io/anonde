package recognizers

import "regexp"

// NewINGSTINRecognizer detects the Indian Goods and Services Tax
// Identification Number (GSTIN), emitted as IN_GSTIN.
//
// Format: fifteen characters. Two-digit state code, the holder's ten-character
// PAN (five letters, four digits, one letter), an entity code (1-9 then A-Z:
// the registration count for that PAN in the state), the letter Z, and a
// check character. The check character is Luhn mod 36 over the alphabet
// 0-9A-Z (intlaGSTINCheck).
//
// Issuing authority: GSTN / CBIC under rule 10 of the CGST Rules 2017.
// Neither publishes the structure or the check algorithm in a form we could
// reach; the structure is the one every GST portal guide repeats, and the
// algorithm is python-stdnum's (stdnum/in_/gstin.py), which we cross-checked
// against it. Presidio's in_gstin_recognizer.py checks the structure only,
// not the check character. Because no issuing-authority text was reachable
// (PLAN §1.9) the recognizer is context-gated; GSTINs are printed next to a
// "GSTIN" label on invoices, so the gate costs little recall.
//
// State codes accepted: 01-38 (38 is Ladakh, created in 2020 after
// python-stdnum's 01-37 list) and 97 (Other Territory). The 99 series
// (non-resident online service providers) does not carry a PAN and is not
// matched.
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

// intlaGSTINCheck computes the GSTIN check character over the first
// fourteen characters: Luhn mod 36 (from the right, every second value is
// doubled, the products are reduced as quotient + remainder of 36, and the
// check is the value that brings the sum to a multiple of 36). Returns 0 on a
// character outside 0-9A-Z.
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
