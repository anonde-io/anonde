package recognizers

import "regexp"

// NewTHTNINRecognizer detects the Thai national identification number
// (เลขประจำตัวประชาชน, TNIN), emitted as TH_TNIN.
//
// Format: thirteen digits. N1 is the person category, N2-N3 the province of
// the registration office (an ISO 3166-2:TH province code), N13 a check digit:
//
//	x   = (13·N1 + 12·N2 + … + 2·N12) mod 11
//	N13 = (11 − x) mod 10
//
// Issuing authority: Bureau of Registration Administration, Department of
// Provincial Administration (DOPA). DOPA does not publish the check-digit
// algorithm in a form we could reach; the formula and the province ranges
// are the ones Presidio's th_tnin_recognizer.py implements (citing the Thai
// Wikipedia article and ISO 3166-2:TH). Because no issuing-authority text
// was reachable (PLAN §1.9) the recognizer is context-gated.
//
// Surfaces: thirteen bare digits, and the 1-4-5-2-1 grouping printed on the
// ID card ("1 2345 67890 12 3", also with hyphens). The province rule is
// Presidio's: N1 1-9, N2N3 a code that exists (10-27, 30-58, 60-67, 70-77,
// 80-86, 90-96).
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
// 1.0 so a thirteen-digit span that also passes the KR RRN checksum (1.0)
// resolves to the existing recognizer deterministically, not on a tie.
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
