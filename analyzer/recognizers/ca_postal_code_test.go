package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestCAPostalCodeRecognizer(t *testing.T) {
	rec := recognizers.NewCAPostalCodeRecognizer()
	intlaTestRun(t, rec, []intlaTestCase{
		{"province anchor", "100 Queen St W, Toronto ON M5H 2N2", "M5H 2N2"},
		{"province anchor with comma", "Montréal, QC, H2X 1Y4", "H2X 1Y4"},
		{"province anchor, no space in code", "Halifax NS B3H3C3", "B3H3C3"},
		{"keyword", "Postal code: K1A 0B1", "K1A 0B1"},
		{"French keyword", "code postal G1R 4P5", "G1R 4P5"},
		{"province name", "Vancouver, British Columbia V6B 1A1", "V6B 1A1"},
		{"lower case under a keyword", "postal code k1a 0b1", "k1a 0b1"},
		{"zip code keyword", "ZIP code: K1A 0B1", "K1A 0B1"},
		{"lower case without the space is a hex run", "postal code k1a0b1", ""},
		{"lower-case hex run near a .zip", "Download build.zip, commit e3b0c4 tagged", ""},
		{"bare zip keyword", "Name: Jane Doe, City: Toronto, Zip: M5V 3L9", "M5V 3L9"},
		{"Spanish keyword", "Código postal: K1A 0B1, Ottawa", "K1A 0B1"},
		{"German PLZ", "PLZ: K1A 0B1 Ottawa", "K1A 0B1"},
		{"Italian CAP", "CAP K1A 0B1 Ottawa", "K1A 0B1"},
		{"German country name", "Adresse: Hauptstraße 5, K1A 0B1 Ottawa, Kanada", "K1A 0B1"},
		{"lower-case cap is not the acronym", "cap K1A 0B1", ""},
		{"inside a www URL after a bracket", "postal code lookup (www.geo.example.com/ca/M5V3L9)", "URL www.geo.example.com/ca/M5V3L9"},
		{"inside a quoted www URL", "postal code \"www.geo.example.com/ca/M5V3L9\"", "URL www.geo.example.com/ca/M5V3L9"},
		{"inside a URL", "postal code https://geo.example.com/ca/M5V3L9/map", "URL https://geo.example.com/ca/M5V3L9/map"},
		{"CSV row", "Jane Doe,123 Main St,Toronto,ON,M5V 3L9", "M5V 3L9"},
		{"TSV row", "Jane Doe\t123 Main St\tToronto\tON\tM5V 3L9", "M5V 3L9"},
		{"camelCase JSON key", `{"postalCode":"M5V 3L9"}`, "M5V 3L9"},
		{"snake_case JSON key", `{"province":"ON","postal_code":"M5V 3L9"}`, "M5V 3L9"},
		{"inside an e-mail domain", "postal code: x@K1A0B1.example.ca", ""},
		{"gated: no anchor, no keyword", "Part number M5H 2N2 is in stock", ""},
		{"lower-case province is not an anchor", "turn on M5H 2N2", ""},
		{"first letter D never used", "postal code D1A 1A1", ""},
		{"first letter W never used", "postal code W1A 1A1", ""},
		{"UK postcode shape", "postcode SW1A 1AA", ""},
		{"digit/letter order wrong", "postal code 1A1 A1A", ""},
		{"inside a longer token", "postal code XM5H 2N2", ""},
		{"email local part", "postal code M5H2N2@example.com", ""},
	})
	// Final scores: the anchor outranks a keyword-only match.
	if a, k := intlaTestScore(t, rec, "Toronto ON M5H 2N2"), intlaTestScore(t, rec, "postal code M5H 2N2"); a != 0.7 || k != 0.6 {
		t.Errorf("scores anchored=%v keyword=%v, want 0.7 / 0.6", a, k)
	}
}
