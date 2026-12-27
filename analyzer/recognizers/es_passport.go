package recognizers

import "regexp"

// NewESPassportRecognizer detects Spanish passport numbers (ES_PASSPORT).
//
// Format: PRADO ESP-AO-04001, three letters then six digits. Two letters and
// six digits is accepted for the older serial (Microsoft Purview's definition).
//
// Gated: the shape also fits order references and product codes. Keywords
// cover es, ca, gl, eu, en, fr, it, de and pt (Presidio keys on es/en only).
func NewESPassportRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "ESPassportRecognizer",
		entity: "ES_PASSPORT",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`(?i)\b[A-Z]{2,3}\d{6}\b`), contextScore: intlaESPassportScore},
		},
		keywords: []string{
			"pasaporte", "passaport", "passport", "passeport", "passaporto", "reisepass",
		},
	}
}

// intlaESPassportScore is the ES_PASSPORT score (final, see intlaRecognizer).
const intlaESPassportScore = 0.8
