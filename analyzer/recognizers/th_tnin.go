package recognizers

import "regexp"

// NewTHTNINRecognizer detects the Thai national identification number
// (TNIN), emitted as TH_TNIN.
//
// Format: thirteen digits, N1 the person category, N2-N3 a province code, N13
// a check digit:
//
//	x   = (13·N1 + 12·N2 + … + 2·N12) mod 11
//	N13 = (11 − x) mod 10
//
// The formula and province ranges are those of Presidio's
// th_tnin_recognizer.py; the issuing authority (DOPA) publishes no algorithm
// we could reach, so the recognizer is context-gated.
//
// Surfaces: thirteen bare digits and the 1-4-5-2-1 card grouping (spaces or
// hyphens). N1 is 1-9, N2N3 an existing province code.
func NewTHTNINRecognizer() *intlaRecognizer {
	const prov = `(?:[134]\d|2[0-7]|5[0-8]|[67][0-7]|8[0-6]|9[0-6])`
	return &intlaRecognizer{
		name:   "THTNINRecognizer",
		entity: "TH_TNIN",
		patterns: []intlaPattern{
			{
				re: regexp.MustCompile(`\b[1-9](?:` + prov + `\d{10}|` +
					` ` + prov + `\d{2} \d{5} \d{2} \d|` +
					`-` + prov + `\d{2}-\d{5}-\d{2}-\d)\b`),
				contextScore: intlaTHTNINScore,
			},
		},
		keywords: []string{
			"thai id", "thai national id", "national id", "id card", "citizen id",
			"identification number", "identity card", "id number",
			"ประชาชน",      // citizen, as in เลขประจำตัวประชาชน / บัตรประชาชน
			"เลขประจำตัว",  // identification number
			"บัตรประจำตัว", // identity card
		},
		acronyms:  []string{"TNIN"},
		normalize: intlaDigits,
		validate:  intlaValidTHTNIN,
	}
}

// intlaTHTNINScore is the TH_TNIN score (final, see intlaRecognizer). Below
// 1.0 so a span that also passes the KR RRN checksum (1.0) resolves
// deterministically, not on a tie.
const intlaTHTNINScore = 0.9

// intlaValidTHTNIN checks the TNIN mod-11 check digit.
func intlaValidTHTNIN(s string) bool {
	if len(s) != 13 || !digitsOnly(s) {
		return false
	}
	sum := 0
	for i := 0; i < 12; i++ {
		sum += (13 - i) * int(s[i]-'0')
	}
	return (11-sum%11)%10 == int(s[12]-'0')
}
