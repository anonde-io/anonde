package recognizers

import (
	"regexp"
	"strings"
)

// GB driver number (16 characters), per DVLA leaflet INS57P "Information on
// driving licences" (gov.uk), "How to check your driver number", which shows
// it printed in four groups, "MORGA 657054 SM 9IJ":
//
//	A  the first 5 letters of the surname, padded with 9 when shorter ("MAN99")
//	B  6 digits: year-of-birth decade, month (2 digits), day (2 digits), year
//	   digit. Women add 5 to the first month digit, so months are 01-12 or 51-62.
//	C  the first 2 initials; "9" when there is only one
//	D  3 computer check characters, "randomly generated as a secure measure"
//
// The 2-digit issue number printed after it is "not part of the driver
// number". The check characters are random, so there is no checksum to
// verify; the date in group B is the only internal consistency check.
//
// The groups may be written together or with single spaces, as on the card.
// Any case: people type "walke803214jd9ab" in chat, and the date check below
// carries the precision (Presidio matches case-insensitively too).
var ukusDrivingLicenceRE = regexp.MustCompile(`(?i)\b[A-Z][A-Z9]{4} ?\d{6} ?[A-Z][A-Z9] ?[A-Z0-9]{3}\b`)

// ukusSurnameFieldRE is group A: letters, then only 9-padding.
var ukusSurnameFieldRE = regexp.MustCompile(`^[A-Z]+9*$`)

// ukusDrivingLicenceCues gate the match. English and German first, then
// French, Spanish and Italian, because the recognizer runs for every
// language. Keys without separators ("DRIVERLICENSE", "führerscheinnr") are
// matched by ukusCueMatch.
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

// ukusDrivingLicenceValid checks group A (letters, then 9-padding only) and
// that group B encodes a calendar-possible birth date. February accepts 29
// because the century is not encoded.
func ukusDrivingLicenceValid(s string) bool {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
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

// NewUKDrivingLicenceRecognizer detects GB driver numbers
// (UK_DRIVING_LICENCE). No checksum, so the match is hard-gated on a licence
// cue. Score 0.85: no other recognizer matches this 16-character shape except
// the context-only USHealthInsuranceMemberIDRecognizer (0.45), which it beats.
func NewUKDrivingLicenceRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "UKDrivingLicenceRecognizer",
		entity:    "UK_DRIVING_LICENCE",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusDrivingLicenceRE, score: 0.85, cues: ukusDrivingLicenceCues},
		},
		valid: ukusDrivingLicenceValid,
	}
}
