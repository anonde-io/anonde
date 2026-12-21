package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Nigerian identifiers. Both are format-only, so both are context-gated.

// NewNGNINRecognizer detects Nigerian National Identification Numbers
// (NG_NIN): eleven digits issued by the National Identity Management
// Commission.
//
// Source: NIMC FAQs (2026), nimc.gov.ng: the NIN "is a unique randomly
// generated 11 digits issued to a successfully enrolled individual". NIMC
// documents no check digit. Presidio's recognizer applies a Verhoeff check;
// no NIMC text supports it, and applying it would drop roughly nine real
// NINs in ten, so none is applied here.
//
// Context-gated; score 0.5 (0.85 boosted). That is above the Romanian
// phone shape's 0.8 on a zero-led eleven-digit run, so a NIN printed next to
// "NIN" keeps its label, and below the 1.0 of checksum-proven eleven-digit
// IDs (AU_ABN, DE Steuer-ID, PL_PESEL) on the same digits.
func NewNGNINRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"NGNINRecognizer",
		"NG_NIN",
		[]string{"*"},
		[][2]any{{`\b\d{11}\b`, 0.5}},
		[]string{
			"nin", "nin number", "nin slip", "national identification number",
			"national identity number", "national id number", "nimc",
			"national identity", "nigerian identification", "nigeria id",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewNGVehicleRegistrationRecognizer detects Nigerian vehicle registration
// plates (NG_VEHICLE_REGISTRATION).
//
// Source: Federal Road Safety Corps plate scheme under the National Road
// Traffic Regulations 2012, as documented on Wikipedia "Vehicle registration
// plates of Nigeria" (citing Vanguard 2013 and Premium Times 2022): since
// 2011 the combination is "ABC-123DE", the first three letters the Local
// Government Area code; before 2011 it was "AB123-CDE".
//
// Format-only, context-gated; score 0.45 (0.8 boosted), below the South
// African plate recognizer (0.85 boosted), which also matches "ABC123GP"-like
// text whose suffix is a ZA province code. Generic words ("vehicle",
// "registration") are not gate words on their own.
func NewNGVehicleRegistrationRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"NGVehicleRegistrationRecognizer",
		"NG_VEHICLE_REGISTRATION",
		[]string{"*"},
		[][2]any{
			{`\b[A-Z]{3}[ \-]?\d{3}[A-Z]{2}\b`, 0.45},       // 2011+: ABC-123DE
			{`\b[A-Z]{2}[ \-]?\d{3}[ \-]?[A-Z]{3}\b`, 0.45}, // before 2011: AB123-CDE
		},
		[]string{
			"plate number", "number plate", "license plate", "licence plate",
			"plate", "vehicle registration", "vehicle number",
			"registration number", "reg no", "frsc",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}
