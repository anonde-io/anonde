package recognizers

import "regexp"

// UK passport number: 9 digits in every series in circulation (HM Passport Office,
// "Basic passport checks 1988 to 2025", gov.uk). Presidio's two letters + seven digits
// contradicts that guide, so this follows HMPO; the letter-prefixed shape is still
// covered in English by ITPassportRecognizer and MedicalLicenseRecognizer.
var ukusPassportRE = regexp.MustCompile(`\b\d{9}\b`)

// ukusPassportCues gate the bare 9 digits, which are everywhere (bank, routing,
// licence numbers), so the passport word is the whole signal.
var ukusPassportCues = []string{
	// en
	"passport", "passports", "passport no", "passport number", "passport #", "uk passport",
	"british passport", "hmpo", "hm passport office", "travel document",
	// de
	"reisepass", "reisepassnummer", "reisepass-nr", "passnummer", "pass-nr", "passnr",
	// fr, es, it
	"passeport", "numéro de passeport", "pasaporte", "passaporto",
}

// NewUKPassportRecognizer detects UK passport numbers (UK_PASSPORT), hard-gated on a
// passport cue. Score 0.8 beats the bare nine-digit recognizers (USDriverLicense 0.6,
// USBank 0.3/0.65) but stays below checksum recognizers (1.0) and a boosted
// USDriverLicense (0.95). A generic cue cannot tell countries apart; either label redacts the span.
func NewUKPassportRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "UKPassportRecognizer",
		entity:    "UK_PASSPORT",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusPassportRE, score: 0.8, cues: ukusPassportCues},
		},
	}
}
