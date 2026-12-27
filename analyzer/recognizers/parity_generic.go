package recognizers

import "github.com/anonde-io/anonde/analyzer"

// ParityGeneric returns the language-independent recognizers added for
// Presidio parity, appended by patternRecognizers() in every engine variant.
//
//   - UUID and GEO_COORDINATES, both for every language. Presidio ships geo
//     off; here its bare decimal pair is hard-gated on a coordinate word.
//
// Both score 0.30, the server's default threshold; see genUUIDScore.
func ParityGeneric() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUUIDRecognizer(),
		NewGeoCoordinatesRecognizer(),
	}
}
