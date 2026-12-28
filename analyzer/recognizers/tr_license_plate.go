package recognizers

import "regexp"

// NewTRLicensePlateRecognizer detects Turkish vehicle registration plates,
// emitted as TR_LICENSE_PLATE.
//
// Format: Karayolları Trafik Yönetmeliği (Resmî Gazete, 19 Feb 2014): province
// code 01-81 plus letters and digits, letters A-Z without Q, W, X. Upper case
// only: lower-case words between numbers are prices and dates ("45 bin 500 TL").
// Gated: format-only. The tail of an Indian registration is reported as the
// whole registration (intlaTRPlateWithin).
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
				within:       intlaTRPlateWithin,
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

// intlaINRegistrationAt matches an Indian registration from its first byte, as
// INVehicleRegistrationRecognizer's regex does.
var intlaINRegistrationAt = regexp.MustCompile(`^[A-Za-z]{2}[\s-]?\d{1,2}[\s-]?[A-Za-z]{1,3}[\s-]?\d{4}\b`)

// intlaTRPlateWithin returns the Indian registration ("MH 12 AB 1234") that
// a plate is the tail of. INVehicleRegistrationRecognizer runs under "en" only.
func intlaTRPlateWithin(text string, s, e int, language string) (int, int, string, bool) {
	if language != "en" || s < 3 || (text[s-1] != ' ' && text[s-1] != '-') {
		return 0, 0, "", false
	}
	if s > 3 && isASCIILetterOrDigit(text[s-4]) {
		return 0, 0, "", false
	}
	loc := intlaINRegistrationAt.FindStringIndex(text[s-3:])
	if loc == nil || s-3+loc[1] < e {
		return 0, 0, "", false
	}
	return s - 3, s - 3 + loc[1], "IN_VEHICLE_REGISTRATION", true
}
