package recognizers

import "regexp"

// NewTRNationalIDRecognizer detects the Turkish national identification
// number (T.C. Kimlik Numarası, TCKN), emitted as TR_NATIONAL_ID.
//
// Format: eleven digits, the first never 0, the last two check digits:
//
//	d10 = (7·(d1+d3+d5+d7+d9) − (d2+d4+d6+d8)) mod 10
//	d11 = (d1+…+d10) mod 10
//
// Issuing authority: Nüfus ve Vatandaşlık İşleri Genel Müdürlüğü (NVİ,
// tckimlik.nvi.gov.tr). NVİ does not publish the algorithm in a form we
// could reach. A Ministry of the Interior statement (2009) confirms the
// eleven digits and that the last two are check digits; the formula above is
// the one implemented identically by Presidio's tr_national_id_recognizer.py,
// python-stdnum (stdnum/tr/tckimlik.py) and the Wikipedia article, and it
// implies the last digit is always even, which the Ministry statement also
// notes. Because no issuing-authority text was reachable (PLAN §1.9) the
// recognizer is context-gated; with a source accepted, the two checks (one
// random number in a hundred passes) are strong enough to run context-free.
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
// intlaRecognizer). Below 1.0 so an eleven-digit span that also passes the
// DE Steuer-ID or PL PESEL checksum (both 1.0) resolves to the existing
// recognizer deterministically, not on an exact tie.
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
	// Go's % keeps the sign of the dividend; normalise into 0..9.
	d10 := ((7*odd-even)%10 + 10) % 10
	if d10 != int(s[9]-'0') {
		return false
	}
	for i := 0; i < 10; i++ {
		sum10 += int(s[i] - '0')
	}
	return sum10%10 == int(s[10]-'0')
}
