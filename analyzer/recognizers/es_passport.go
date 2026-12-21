package recognizers

import "regexp"

// NewESPassportRecognizer detects Spanish passport numbers, emitted as
// ES_PASSPORT.
//
// Format source: Council of the EU, PRADO register, Spanish passport
// ESP-AO-04001: the serial number has the format AAANNNNNN, three letters
// then six digits. Passports issued before that format carried a shorter
// serial; Microsoft Purview's Spain-passport definition gives eight or nine
// letters and digits, so two letters and six digits is accepted too (that
// series has expired, but archived documents still carry it, and the gate
// below keeps the wider surface precise).
//
// Gated: a format-only surface needs context; three letters and six digits is
// also the shape of order references and product codes. Keywords cover the
// languages a Spanish passport is mentioned in (es, ca, gl, eu, en) plus fr,
// it, de and pt, so a passport number in a foreign-language form is still
// caught (Presidio's es_passport_recognizer.py keys on es/en only).
func NewESPassportRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "ESPassportRecognizer",
		entity: "ES_PASSPORT",
		patterns: []intlaPattern{
			{re: regexp.MustCompile(`(?i)\b[A-Z]{2,3}\d{6}\b`), contextScore: intlaESPassportScore},
		},
		// Prefix matches: "pasaporte" also covers eu "pasaportea", "passaport"
		// covers ca "passaport" and pt/gl "passaporte".
		keywords: []string{
			"pasaporte", "passaport", "passport", "passeport", "passaporto", "reisepass",
		},
	}
}

// intlaESPassportScore is the ES_PASSPORT score (final, see intlaRecognizer).
const intlaESPassportScore = 0.8
