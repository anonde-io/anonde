package recognizers

import "regexp"

// NewTRLicensePlateRecognizer detects Turkish vehicle registration plates
// (tescil plakası), emitted as TR_LICENSE_PLATE.
//
// Format source: Karayolları Trafik Yönetmeliği (Highway Traffic
// Regulation), as amended in Resmî Gazete 19 February 2014: after the
// province code come letter and digit groups of one letter and four or five
// digits, two letters and three or four digits, or three letters and two or
// three digits. Province codes are 01-81 (the 81 provinces, Presidio
// tr_license_plate_recognizer.py). The regulation does not list excluded
// letters in the text we could reach, so any A-Z is accepted (Presidio drops
// Q W X; under the context gate the wider set cannot miss a real plate).
// Written with spaces ("34 ABC 123"), hyphens, or no separator.
//
// Gated: a format-only surface (PLAN §2.3). A plate that is the tail of a
// letter-prefixed plate ("MH 12 AB 1234", an Indian registration) is
// rejected, because its span would sit inside the wider
// IN_VEHICLE_REGISTRATION finding and could displace it. The "TR" country
// band in front of a Turkish plate is allowed.
func NewTRLicensePlateRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "TRLicensePlateRecognizer",
		entity: "TR_LICENSE_PLATE",
		patterns: []intlaPattern{
			{
				re: regexp.MustCompile(`(?i)\b(?:0[1-9]|[1-7]\d|8[01])[ -]?` +
					`(?:[A-Z][ -]?\d{4,5}|[A-Z]{2}[ -]?\d{3,4}|[A-Z]{3}[ -]?\d{2,3})\b`),
				contextScore: intlaTRPlateScore,
				require:      intlaTRPlateNotTail,
			},
		},
		keywords: []string{
			"plaka", "plakası", "plakasi", "plakalı", "plakali",
			"araç", "arac", "taşıt", "tasit", "ruhsat", "trafik",
			"license plate", "licence plate", "number plate", "registration plate",
			"vehicle registration", "plate", "kennzeichen",
		},
	}
}

// intlaTRPlateScore is the TR_LICENSE_PLATE score (final, see
// intlaRecognizer).
const intlaTRPlateScore = 0.7

// intlaTRPlateNotTail rejects a plate at [s,e) that follows a
// two-capital-letter group and a single separator ("MH 12 AB 1234"): the
// state code of an Indian registration whose tail looks like a Turkish
// plate. "TR" is the Turkish country band and is allowed; mixed or lower case
// ("No", "is") is ordinary text and is allowed too.
func intlaTRPlateNotTail(text string, s, _ int) bool {
	if s < 3 || (text[s-1] != ' ' && text[s-1] != '-') {
		return true
	}
	a, b := text[s-3], text[s-2]
	if !intlaIsUpper(a) || !intlaIsUpper(b) {
		return true
	}
	if s > 3 && intlaIsWordByte(text[s-4]) {
		return true
	}
	return a == 'T' && b == 'R'
}

func intlaIsUpper(b byte) bool { return b >= 'A' && b <= 'Z' }
