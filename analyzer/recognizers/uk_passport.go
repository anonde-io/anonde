package recognizers

import "regexp"

// UK passport number: 9 numerical digits. Source: HM Passport Office, "Basic
// passport checks 1988 to 2025" (gov.uk, 2025_BasicPassportChecks_1.1.pdf),
// which describes every series in circulation (the 2010 e-Passport and series
// B, C and D) as numbered with "9 digits" / "9 numerical digits", and warns
// that the thin-film patch serial (3 letters + 4 digits + check symbol) is a
// different number.
//
// Presidio's UkPassportRecognizer matches two letters + seven digits
// ("2015 onwards"). The HMPO guide contradicts that for every series it
// lists, so this recognizer follows HMPO. The letter-prefixed shape is still
// covered in English by ITPassportRecognizer and MedicalLicenseRecognizer.
var ukusPassportRE = regexp.MustCompile(`\b\d{9}\b`)

// ukusPassportCues gate the bare 9 digits. A 9-digit number is everywhere
// (bank and routing numbers, US driver's licences, order numbers), so the
// passport word is the whole signal. English and German, then French,
// Spanish and Italian, because the recognizer runs for every language.
var ukusPassportCues = []string{
	// en
	"passport", "passports", "passport no", "passport number", "passport #", "uk passport",
	"british passport", "hmpo", "hm passport office", "travel document",
	// de
	"reisepass", "reisepassnummer", "reisepass-nr", "passnummer", "pass-nr", "passnr",
	// fr, es, it
	"passeport", "numéro de passeport", "pasaporte", "passaporto",
}

// NewUKPassportRecognizer detects UK passport numbers (UK_PASSPORT).
// Format-only, so the match is hard-gated on a passport cue.
//
// Score 0.8 sits above the bare-digit recognizers that also match nine
// digits in English (USDriverLicenseRecognizer 0.6, USBankRecognizer 0.3 or
// 0.65 when boosted), so "passport number 123456789" types as UK_PASSPORT.
// It stays below the checksum recognizers (ABA routing, AU TFN at 1.0) and
// below USDriverLicenseRecognizer when its own licence keywords boost it to
// 0.95. A generic "passport" cue cannot tell a UK passport from another
// country's 9-digit one; either label redacts the whole span.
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
