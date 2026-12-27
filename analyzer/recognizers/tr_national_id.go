package recognizers

import "regexp"

// NewTRNationalIDRecognizer detects the Turkish national identification
// number (TCKN), emitted as TR_NATIONAL_ID.
//
// Format: eleven digits, the first never 0, the last two check digits:
//
//	d10 = (7·(d1+d3+d5+d7+d9) − (d2+d4+d6+d8)) mod 10
//	d11 = (d1+…+d10) mod 10
//
// The formula matches Presidio's tr_national_id_recognizer.py and
// python-stdnum (stdnum/tr/tckimlik.py); the issuing authority (NVİ) publishes
// no algorithm we could reach, so the recognizer is context-gated.
func NewTRNationalIDRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "TRNationalIDRecognizer",
		entity: "TR_NATIONAL_ID",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`\b[1-9]\d{10}\b`), contextScore: intlaTRNationalIDScore},
		},
		keywords: []string{
			"kimlik", "tckn", "tc no", "t.c. no", "tc kimlik", "t.c. kimlik",
			"nüfus", "vatandaşlık", "vatandaslik",
			"national id", "identity number", "identification number", "id number",
			"turkish id", "türk kimlik",
		},
		acronyms:  []string{"TC", "T.C.", "TCKN", "TCKNO", "TCNO"},
		normalize: intlaDigits,
		validate:  intlaValidTCKN,
	}
}

// intlaTRNationalIDScore is the TR_NATIONAL_ID score (final, see
// intlaRecognizer). Below 1.0 so a span that also passes DE Steuer-ID or PL
// PESEL (1.0) resolves deterministically, not on a tie.
const intlaTRNationalIDScore = 0.9

// intlaValidTCKN checks the two TCKN check digits.
func intlaValidTCKN(s string) bool {
	if len(s) != 11 || !digitsOnly(s) || s[0] == '0' {
		return false
	}
	odd, even, sum10 := 0, 0, 0
	for i := 0; i < 9; i++ {
		d := int(s[i] - '0')
		if i%2 == 0 {
			odd += d
		} else {
			even += d
		}
	}
	// Go's % keeps the dividend's sign; normalise into 0..9.
	d10 := ((7*odd-even)%10 + 10) % 10
	if d10 != int(s[9]-'0') {
		return false
	}
	for i := 0; i < 10; i++ {
		sum10 += int(s[i] - '0')
	}
	return sum10%10 == int(s[10]-'0')
}
