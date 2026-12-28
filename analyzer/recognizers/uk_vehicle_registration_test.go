package recognizers

import "testing"

func TestUKVehicleRegistrationRecognizer(t *testing.T) {
	r := NewUKVehicleRegistrationRecognizer()
	ukusRun(t, r, "UK_VEHICLE_REGISTRATION", []ukusCase{
		{name: "no-break space", text: "Vehicle registration AB51\u00a0ABC", want: []string{"AB51\u00a0ABC"}},
		{name: "suffix no-break spaces", text: "Registration: ABC\u00a0123\u00a0D", want: []string{"ABC\u00a0123\u00a0D"}},
		// Current format (INF104): memory tag, age identifier, 3 letters.
		{name: "current", text: "Vehicle registration: AB51 ABC", want: []string{"AB51 ABC"}, score: 0.6},
		{name: "current March id", text: "my car LV26 XYZ is parked", want: []string{"LV26 XYZ"}, score: 0.6},
		{name: "current no space", text: "reg YK73ZZT", want: []string{"YK73ZZT"}},
		{name: "current hyphen", text: "number plate SB24-RTA", want: []string{"SB24-RTA"}},
		{name: "future scheme id", text: "registration MA88 ABC", want: []string{"MA88 ABC"}},
		{name: "German cue", text: "Kennzeichen des Fahrzeugs: WR19 BCD", want: []string{"WR19 BCD"}},
		{name: "snake key", text: `{"vehicle_registration": "AB51 ABC"}`, want: []string{"AB51 ABC"}},
		{name: "plate key", text: `{"license_plate": "AB51 ABC"}`, want: []string{"AB51 ABC"}},
		// Older formats with a registration cue.
		{name: "prefix", text: "registration A123 BCD (1983)", want: []string{"A123 BCD"}, score: 0.5},
		{name: "suffix", text: "classic, reg ABC 123D", want: []string{"ABC 123D"}, score: 0.5},

		// Age identifiers 00 and 01 are never issued.
		{name: "age 00", text: "registration AB00 ABC"},
		{name: "age 01", text: "registration AB01 ABC"},
		// First letter must be a DVLA region (no I, J, Q, T, U, X, Z).
		{name: "region T", text: "registration TA51 ABC"},
		{name: "region X", text: "registration XA51 ABC"},
		// Memory tag second letter never I, Q or Z.
		{name: "tag AI", text: "registration AI51 ABC"},
		// No cue.
		{name: "no cue", text: "batch AB51 ABC shipped"},
		// "van" is not a cue: Dutch surnames.
		{name: "van surname", text: "van der Berg AB12 CDE"},
		// Legacy shapes need a registration word, not just "car": "BMW 320D"
		// is the suffix shape.
		{name: "car model", text: "the car is a BMW 320D estate"},
		{name: "prefix no reg cue", text: "the car A123 BCD"},
		// Any case next to a registration word; a plain vehicle word is not
		// enough for lower case ("my gt86 and the car").
		{name: "lower with reg cue", text: "registration ab51 abc", want: []string{"ab51 abc"}, score: 0.6},
		{name: "lower with car only", text: "my gt86 and the car"},
		{name: "upper with car", text: "my car GT86 ABC", want: []string{"GT86 ABC"}},
		// Keys without separators, and French / Spanish / Italian cues.
		{name: "caps key", text: `{"LICENSEPLATE":"AB51 ABC"}`, want: []string{"AB51 ABC"}},
		{name: "glued key", text: `{"VEHICLEREGISTRATION": "AB51 ABC"}`, want: []string{"AB51 ABC"}},
		{name: "French cue", text: "Immatriculation : AB51 ABC", want: []string{"AB51 ABC"}},
		{name: "Italian cue", text: "targa AB51 ABC", want: []string{"AB51 ABC"}},
		// Embedded tokens.
		{name: "embedded", text: "registration XAB51 ABCX"},
		// Neighbouring UK shapes.
		{name: "postcode", text: "vehicle kept at EC1A 1BB"},
		{name: "NINO", text: "vehicle owner NINO AB123456C"},
	})
}

func TestUKUSVRMAgeIDValid(t *testing.T) {
	for _, s := range []string{"AB51 ABC", "AB02ABC", "AB99 ABC", "A123 BCD", "ABC 123D"} {
		if !ukusVRMAgeIDValid(s) {
			t.Errorf("%q: want valid", s)
		}
	}
	for _, s := range []string{"AB00 ABC", "AB01ABC", "AB01-ABC"} {
		if ukusVRMAgeIDValid(s) {
			t.Errorf("%q: want invalid", s)
		}
	}
}
