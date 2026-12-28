package recognizers

import (
	"regexp"
	"strings"
)

// GB driver number (16 characters), DVLA leaflet INS57P: surname (5, 9-padded), 6 date
// digits (month +5 on the first digit for women), 2 initials ("9" if one), 3 random
// characters. No checksum, so the date check carries the precision. Glued it matches
// in any case, as Presidio; spaced only in upper case, since four lower-case words
// fit the shape ("train 103194 at 5pm").
var (
	ukusDrivingLicenceRE       = regexp.MustCompile(`(?i)\b[A-Z][A-Z9]{4}\d{6}[A-Z][A-Z9][A-Z0-9]{3}\b`)
	ukusDrivingLicenceSpacedRE = regexp.MustCompile(
		`\b[A-Z][A-Z9]{4}` + ukusSpace + `\d{6}` + ukusSpace + `[A-Z][A-Z9]` + ukusSpace + `[A-Z0-9]{3}\b`,
	)
)

// ukusSurnameFieldRE is group A: letters, then only 9-padding.
var ukusSurnameFieldRE = regexp.MustCompile(`^[A-Z]+9*$`)

// ukusDrivingLicenceCues gate the match: English and German first, then French,
// Spanish and Italian, since the recognizer runs for every language.
var ukusDrivingLicenceCues = []string{
	// en
	"driving licence", "driving license", "driver's licence", "driver's license",
	"drivers licence", "drivers license", "driver licence", "driver license", "driver number",
	"licence number", "license number", "licence no", "license no", "licence", "license",
	"dvla", "dl", "dl number", "photocard",
	// de
	"führerschein", "führerscheinnummer", "führerschein-nr", "fahrerlaubnis",
	"fuehrerschein", "fuehrerscheinnummer",
	// fr, es, it
	"permis de conduire", "permis", "permiso de conducir", "carnet de conducir",
	"licencia de conducir", "patente di guida", "patente",
}

// ukusDrivingLicenceValid checks group A and that group B is a possible birth date
// (February takes 29: the century is not encoded).
func ukusDrivingLicenceValid(s string) bool {
	s = strings.ToUpper(ukusSpaceStrip.Replace(s))
	if len(s) != 16 || !ukusSurnameFieldRE.MatchString(s[:5]) {
		return false
	}
	month := int(s[6]-'0')*10 + int(s[7]-'0')
	if month > 50 {
		month -= 50
	}
	day := int(s[8]-'0')*10 + int(s[9]-'0')
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	daysIn := [13]int{0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	return day <= daysIn[month]
}

// NewUKDrivingLicenceRecognizer detects GB driver numbers (UK_DRIVING_LICENCE).
// No checksum, so it is hard-gated on a licence cue. Score 0.85 beats the
// context-only USHealthInsuranceMemberIDRecognizer (0.45).
func NewUKDrivingLicenceRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "UKDrivingLicenceRecognizer",
		entity:    "UK_DRIVING_LICENCE",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusDrivingLicenceRE, score: 0.85, cues: ukusDrivingLicenceCues},
			{re: ukusDrivingLicenceSpacedRE, score: 0.85, cues: ukusDrivingLicenceCues},
		},
		valid: ukusDrivingLicenceValid,
	}
}
