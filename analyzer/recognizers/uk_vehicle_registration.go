package recognizers

import "regexp"

// Current UK registration format (from 2001), DVLA leaflet INF104 (gov.uk, July 2024),
// sections 03 and 05:
//
//   - 2-letter memory tag: the first letter is the region; the second is A-Y minus I and Q.
//   - 2-digit age identifier: the year, or year + 50 from September. The table runs to 79
//     and "will continue", so every value except 00 and 01 is valid; a range ending today
//     would leak plates once stale.
//   - a space and 3 random letters; INF104 excludes none, so A-Z.
var ukusVRMCurrentRE = regexp.MustCompile(`\b[A-HK-PR-SVWY][A-HJ-PR-Y](\d{2})[ -]?[A-Z]{3}\b`)

// ukusVRMCurrentAnyCaseRE is the same shape in any case. Lower case collides with prose
// ("my gt86 and the car"), so it needs a registration word (ukusVRMLegacyCues).
var ukusVRMCurrentAnyCaseRE = regexp.MustCompile(`(?i)\b[A-HK-PR-SVWY][A-HJ-PR-Y](\d{2})[ -]?[A-Z]{3}\b`)

// Older formats follow Presidio's uk_vehicle_registration_recognizer (INF104 documents
// only the current one) with a stricter cue list:
//
//   - prefix (1983-2001): year letter, 1-3 digits, 3 letters ("A123 BCD")
//   - suffix (1963-1983): 3 letters, 1-3 digits, year letter ("ABC 123D")
//
// Year letters exclude I, O, Q, U and Z.
var (
	ukusVRMPrefixRE = regexp.MustCompile(`\b[A-HJ-NPR-TV-Y]\d{1,3}[ -]?[A-HJ-PR-Y][A-HJ-PR-Z]{2}\b`)
	ukusVRMSuffixRE = regexp.MustCompile(`\b[A-HJ-PR-Z]{3}[ -]?\d{1,3}[ -]?[A-HJ-NPR-TV-Y]\b`)
)

// ukusVRMCues gate the current format. "van" is left out: it is mostly a Dutch
// surname part.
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

// ukusVRMLegacyCues gate the older formats; plain vehicle words are left out
// ("BMW 320D" has the suffix shape).
var ukusVRMLegacyCues = []string{
	"registration", "registration number", "registration mark", "reg", "reg no",
	"number plate", "numberplate", "licence plate", "license plate", "plate", "vrn", "vrm",
	"dvla", "v5c", "logbook", "registered keeper", "vehicle registration",
	"kennzeichen", "fahrzeugkennzeichen", "nummernschild",
	"immatriculation", "plaque", "matrícula", "matricula", "targa",
}

// ukusVRMAgeIDValid rejects current-format plates with age identifier 00 or 01,
// which INF104 never issues.
func ukusVRMAgeIDValid(s string) bool {
	m := ukusVRMCurrentAnyCaseRE.FindStringSubmatch(s)
	if m == nil || len(m[0]) != len(s) {
		return true // prefix or suffix format
	}
	return m[1] != "00" && m[1] != "01"
}

// NewUKVehicleRegistrationRecognizer detects UK vehicle registration marks
// (UK_VEHICLE_REGISTRATION). Format-only, so context-gated. Scores: current 0.6, older 0.5.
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
