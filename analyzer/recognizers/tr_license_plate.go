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
// tr_license_plate_recognizer.py). Letters are the Latin capitals of the
// Turkish alphabet (Türk Dil Kurumu: 29 letters, no Q, W or X); plates use
// no Ç Ğ İ Ö Ş Ü. Presidio's class [A-PR-VY-Z] is the same set. Plates
// are printed in capitals, so the letters match upper case only: in the
// Turkish text that opens the gate, lower- and mixed-case words between
// numbers are prices, units and dates ("45 bin 500 TL", "12 km 300",
// "15 Kas 24"). Written with spaces ("34 ABC 123"), hyphens, or no
// separator.
//
// Gated: a format-only surface needs context. A match that is the tail of an
// Indian registration ("MH 12 AB 1234") is rejected when
// INVehicleRegistrationRecognizer would report the whole registration, so
// the narrower TR span never displaces it.
func NewTRLicensePlateRecognizer() *intlaRecognizer {
	return &intlaRecognizer{
		name:   "TRLicensePlateRecognizer",
		entity: "TR_LICENSE_PLATE",
		patterns: []intlaPattern{
			{
				re: regexp.MustCompile(`\b(?:0[1-9]|[1-7]\d|8[01])[ -]?` +
					`(?:` + intlaTRPlateLetter + `[ -]?\d{4,5}|` +
					intlaTRPlateLetter + `{2}[ -]?\d{3,4}|` +
					intlaTRPlateLetter + `{3}[ -]?\d{2,3})\b`),
				contextScore: intlaTRPlateScore,
				require:      intlaTRPlateNotTail,
			},
		},
		keywords: []string{
			"plaka", "plakası", "plakasi", "plakalı", "plakali",
			"araç", "arac", "taşıt", "tasit", "ruhsat", "trafik",
			"license plate", "licence plate", "number plate", "registration plate",
			"plate", "vehicle registration", "kennzeichen",
		},
	}
}

// intlaTRPlateScore is the TR_LICENSE_PLATE score (final, see
// intlaRecognizer).
const intlaTRPlateScore = 0.7

// intlaTRPlateLetter is one plate letter: A-Z without Q, W and X.
const intlaTRPlateLetter = `[A-PR-VYZ]`

// intlaINRegistrationAt matches an Indian registration from its first
// byte, the way INVehicleRegistrationRecognizer's regex does.
var intlaINRegistrationAt = regexp.MustCompile(`^[A-Za-z]{2}[\s-]?\d{1,2}[\s-]?[A-Za-z]{1,3}[\s-]?\d{4}\b`)

// intlaTRPlateNotTail rejects a plate at [s,e) that is the tail of an
// Indian registration INVehicleRegistrationRecognizer reports: two letters
// and one separator right before it ("MH 12 AB 1234"), the whole thing in
// that recognizer's shape, under a language it runs for ("en"). Anywhere
// else the TR match stands: "PLAKA NO 34 ABC 123" is not an Indian shape,
// and in other languages no wider finding exists to displace.
func intlaTRPlateNotTail(text string, s, e int, language string) bool {
	if language != "en" || s < 3 || (text[s-1] != ' ' && text[s-1] != '-') {
		return true
	}
	if s > 3 && intlaIsWordByte(text[s-4]) {
		return true
	}
	loc := intlaINRegistrationAt.FindStringIndex(text[s-3:])
	return loc == nil || s-3+loc[1] < e
}
