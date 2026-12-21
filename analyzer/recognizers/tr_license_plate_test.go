package recognizers_test

import (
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
		{"3 letters 3 digits", "plate 34 ABC 123", "34 ABC 123"},
		{"no separator", "plaka 34ABC123", "34ABC123"},
		{"hyphenated", "plaka 34-ABC-123", "34-ABC-123"},
		{"TR country band in front", "plate TR 34 ABC 123", "34 ABC 123"},
		{"province 82 does not exist", "plaka 82 ABC 123", ""},
		{"province 00 does not exist", "plaka 00 ABC 123", ""},
		{"3 letters 4 digits is not a combination", "plaka 34 ABC 1234", ""},
		{"1 letter 3 digits is not a combination", "plaka 34 A 123", ""},
		{"gated: no keyword", "Room 34 ABC 123", ""},
		{"tail of an Indian registration", "plate MH 12 AB 1234", ""},
		{"window cut mid-word cannot fake a keyword", "des caractéristiques uniques, des permis de conduire tels que R7 FRA 67GK3206 3", ""},
	})
}
