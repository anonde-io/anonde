package recognizers

import "github.com/anonde-io/anonde/analyzer"

// ParityGeneric returns the language-independent recognizers added for
// Presidio parity (UUID, GEO_COORDINATES), appended by patternRecognizers() in
// every engine variant. Both score 0.30 (see genUUIDScore); Presidio ships geo
// off, here its bare decimal pair is gated on a coordinate word.
func ParityGeneric() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUUIDRecognizer(),
		NewGeoCoordinatesRecognizer(),
	}
}
