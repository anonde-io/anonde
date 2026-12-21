package recognizers

import "regexp"

// Current UK registration format (from 1 September 2001), per DVLA leaflet
// INF104 "Vehicle registration numbers and number plates" (gov.uk, July 2024
// edition), sections 03 and 05:
//
//   - a 2-letter DVLA memory tag. The first letter is the region; the table
//     lists A B C D E F G H K L M N O P R S V W Y. "We will not use I, Q or Z
//     in local memory tags", so the second letter is A-Y minus I and Q.
//   - a 2-digit age identifier: the year (March issue, 02 for 2002) or the
//     year plus 50 (September issue, 51 for September 2001). The table runs
//     to 79 (September 2029) and "this pattern will continue until all
//     possible variations have been used", so every value except 00 and 01 is
//     either issued or scheduled. A range that stops at today's date would
//     start leaking real plates the day it went stale.
//   - a space and 3 random letters. INF104 names no excluded random letter
//     ("we will only use Z as a random letter"), so all of A-Z are accepted.
var ukusVRMCurrentRE = regexp.MustCompile(`\b[A-HK-PR-SVWY][A-HJ-PR-Y](\d{2})[ -]?[A-Z]{3}\b`)

// ukusVRMCurrentAnyCaseRE is the same shape in any case ("ab51 abc", as
// people type it). Lower case collides with prose ("my gt86 and the car"),
// so it only counts next to a registration word (ukusVRMLegacyCues), never a
// plain vehicle word.
var ukusVRMCurrentAnyCaseRE = regexp.MustCompile(`(?i)\b[A-HK-PR-SVWY][A-HJ-PR-Y](\d{2})[ -]?[A-Z]{3}\b`)

// Older formats, still seen on classic cars and in historic records. INF104
// documents only the current format, and no authoritative source for these
// was reachable, so they follow Presidio's uk_vehicle_registration_recognizer
// and take a stricter cue list than the current format:
//
//   - prefix (1983-2001): year letter, 1-3 digits, 3 letters ("A123 BCD")
//   - suffix (1963-1983): 3 letters, 1-3 digits, year letter ("ABC 123D")
//
// Year letters exclude I, O, Q, U and Z.
var (
	ukusVRMPrefixRE = regexp.MustCompile(`\b[A-HJ-NPR-TV-Y]\d{1,3}[ -]?[A-HJ-PR-Y][A-HJ-PR-Z]{2}\b`)
	ukusVRMSuffixRE = regexp.MustCompile(`\b[A-HJ-PR-Z]{3}[ -]?\d{1,3}[ -]?[A-HJ-NPR-TV-Y]\b`)
)

// ukusVRMCues gate the current format: vehicle words are enough, because the
// 2-letter + 2-digit + 3-letter shape is rare in prose. "van" is left out: it
// is far more often part of a Dutch surname ("van der Berg") than a vehicle.
var ukusVRMCues = []string{
	// en
	"registration", "registration number", "registration mark", "reg", "reg no",
	"number plate", "numberplate", "licence plate", "license plate", "plate", "vrn", "vrm",
	"dvla", "v5c", "logbook", "registered keeper", "vehicle", "car", "motorcycle",
	"motorbike", "lorry", "mot", "insured vehicle",
	// de
	"kennzeichen", "fahrzeugkennzeichen", "nummernschild", "fahrzeug", "kfz",
	// fr, es, it
	"immatriculation", "plaque", "matrícula", "matricula", "targa", "véhicule", "vehículo",
	"veicolo",
}

// ukusVRMLegacyCues gate the older formats. Plain vehicle words are left out:
// "BMW 320D" has the suffix shape and sits next to "car" all the time.
var ukusVRMLegacyCues = []string{
	"registration", "registration number", "registration mark", "reg", "reg no",
	"number plate", "numberplate", "licence plate", "license plate", "plate", "vrn", "vrm",
	"dvla", "v5c", "logbook", "registered keeper", "vehicle registration",
	"kennzeichen", "fahrzeugkennzeichen", "nummernschild",
	"immatriculation", "plaque", "matrícula", "matricula", "targa",
}

// ukusVRMAgeIDValid accepts a current-format registration unless its age
// identifier is 00 or 01, the two values the INF104 scheme never issues.
// Older formats carry no age identifier and always pass.
func ukusVRMAgeIDValid(s string) bool {
	m := ukusVRMCurrentAnyCaseRE.FindStringSubmatch(s)
	if m == nil || len(m[0]) != len(s) {
		return true // prefix or suffix format
	}
	return m[1] != "00" && m[1] != "01"
}

// NewUKVehicleRegistrationRecognizer detects UK vehicle registration marks
// (UK_VEHICLE_REGISTRATION, Presidio's entity name). Format-only, so every
// match is context-gated. Scores: current format 0.6, older formats 0.5.
func NewUKVehicleRegistrationRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "UKVehicleRegistrationRecognizer",
		entity:    "UK_VEHICLE_REGISTRATION",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusVRMCurrentRE, score: 0.6, cues: ukusVRMCues},
			{re: ukusVRMCurrentAnyCaseRE, score: 0.6, cues: ukusVRMLegacyCues},
			{re: ukusVRMPrefixRE, score: 0.5, cues: ukusVRMLegacyCues},
			{re: ukusVRMSuffixRE, score: 0.5, cues: ukusVRMLegacyCues},
		},
		valid: ukusVRMAgeIDValid,
	}
}
