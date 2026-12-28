package recognizers_test

import (
	"context"
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestTRLicensePlateRecognizer(t *testing.T) {
	rec := recognizers.NewTRLicensePlateRecognizer()
	intlaTestRun(t, rec, []intlaTestCase{
		{"1 letter 4 digits", "Araç plakası: 06 A 1234", "06 A 1234"},
		{"1 letter 5 digits", "plaka 06 A 12345", "06 A 12345"},
		{"2 letters 3 digits", "plaka: 35 JK 123", "35 JK 123"},
		{"2 letters 4 digits", "license plate 34 AB 1234", "34 AB 1234"},
		{"3 letters 2 digits", "plaka 34 ABC 12", "34 ABC 12"},
		{"3 letters 3 digits", "plate no 34 ABC 123", "34 ABC 123"},
		{"all capitals", "ARAÇ PLAKA NO 34 ABC 123 OLAN ARAÇ", "34 ABC 123"},
		{"after an all-caps word that is not an Indian shape", "VEHICLE REGISTRATION ID 34 ABC 123", "34 ABC 123"},
		{"no separator", "plaka 34ABC123", "34ABC123"},
		{"hyphenated", "plaka 34-ABC-123", "34-ABC-123"},
		{"TR country band in front", "plate number TR 34 ABC 123", "34 ABC 123"},
		{"Q W X are not plate letters", "license plate 20 X 1500", ""},
		{"dimensions after the word plate", "Steel plate 20 x 1500 mm", ""},
		{"platelets", "Platelets 50 x 1000/uL on admission.", ""},
		{"bare plate keyword", "Plate: 34 ABC 123", "34 ABC 123"},
		{"lower-case letters are not plate letters", "plaka 34 abc 123", ""},
		{"province 82 does not exist", "plaka 82 ABC 123", ""},
		{"province 00 does not exist", "plaka 00 ABC 123", ""},
		{"3 letters 4 digits is not a combination", "plaka 34 ABC 1234", ""},
		{"1 letter 3 digits is not a combination", "plaka 34 A 123", ""},
		{"gated: no keyword", "Room 34 ABC 123", ""},
		{"tail of an Indian registration (en)", "license plate MH 12 AB 1234", "IN_VEHICLE_REGISTRATION MH 12 AB 1234"},
		{"all-caps keyword with dotless i", "TAŞIT: 34 ABC 123", "34 ABC 123"},
		{"window cut mid-word cannot fake a keyword", "des caractéristiques uniques, des permis de conduire tels que R7 FRA 67GK3206 3", ""},
	})
}

// TestTRLicensePlateRecognizer_IndianTailOnlyUnderEnglish pins the Indian
// registration around a plate to language "en", where
// INVehicleRegistrationRecognizer runs, and to requests that want it.
func TestTRLicensePlateRecognizer_IndianTailOnlyUnderEnglish(t *testing.T) {
	rec := recognizers.NewTRLicensePlateRecognizer()
	text := "PLAKA NO 34 AB 1234"
	for _, tc := range []struct {
		lang     string
		entities []string
		want     string
	}{
		{"en", nil, "IN_VEHICLE_REGISTRATION NO 34 AB 1234"},
		{"en", []string{"tr_license_plate", "in_vehicle_registration"}, "IN_VEHICLE_REGISTRATION NO 34 AB 1234"},
		{"en", []string{"TR_LICENSE_PLATE"}, "TR_LICENSE_PLATE 34 AB 1234"},
		{"tr", nil, "TR_LICENSE_PLATE 34 AB 1234"},
		{"de", nil, "TR_LICENSE_PLATE 34 AB 1234"},
	} {
		res, err := rec.Analyze(context.Background(), text, tc.entities, tc.lang)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 {
			t.Fatalf("%s %v: %d findings, want 1", tc.lang, tc.entities, len(res))
		}
		if got := res[0].EntityType + " " + text[res[0].Start:res[0].End]; got != tc.want || res[0].Score != 0.7 {
			t.Errorf("%s %v: %q at %v, want %q at 0.7", tc.lang, tc.entities, got, res[0].Score, tc.want)
		}
	}
}

// TestTRLicensePlateRecognizer_TurkishProse pins prices, units and dates as
// non-plates in Turkish text that opens the gate.
func TestTRLicensePlateRecognizer_TurkishProse(t *testing.T) {
	rec := recognizers.NewTRLicensePlateRecognizer()
	intlaTestRunIn(t, rec, "tr", []intlaTestCase{
		{"price in thousands", "Araç 45 bin 500 TL'ye satıldı.", ""},
		{"price and mileage", "Aracın fiyatı 25 bin 750 lira, km 60 bin 200.", ""},
		{"distance", "Trafik kazası 12 km 300 m ileride", ""},
		{"date", "Araç muayene tarihi 15 Kas 24, ruhsat sahibi Ali", ""},
		{"plate next to a price", "plaka sorgulama: 34 ABC 123 ve fiyat 34 bin 500 TL", "34 ABC 123"},
	})
}
