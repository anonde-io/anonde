package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Nigerian identifiers. Both are format-only, so both are context-gated.

// NewNGNINRecognizer detects Nigerian National Identification Numbers (NG_NIN):
// eleven digits.
//
// Source: NIMC FAQs (nimc.gov.ng). NIMC documents no check digit, so none is
// applied (Presidio's Verhoeff check would drop most real NINs).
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

// NewNGVehicleRegistrationRecognizer detects Nigerian plates (NG_VEHICLE_REGISTRATION).
//
// Source: FRSC plate scheme (Wikipedia "Vehicle registration plates of
// Nigeria"): ABC-123DE since 2011, AB123-CDE before. Scored below the South
// African plate recognizer on shared "ABC123GP" text. Generic words such as
// "vehicle" are not gate words on their own.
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
