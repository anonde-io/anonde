package recognizers

import "github.com/anonde-io/anonde/analyzer"

// ParityGeneric returns the language-independent recognizers added for
// Presidio parity.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
//   - UUIDRecognizer (UUID): on for every language, like Presidio. The
//     version and variant checks are the gate.
//   - GeoCoordinatesRecognizer (GEO_COORDINATES): on for every language.
//     Presidio ships its version off; anonde turns it on because the one
//     notation with no evidence of its own, a bare decimal pair, is
//     hard-gated on a coordinate word nearby (see geo_coordinates.go).
//
// Both score 0.30, the server's default threshold: every other finding that
// passes that threshold scores at least as much, so neither replaces one in
// conflict resolution; see genUUIDScore.
func ParityGeneric() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUUIDRecognizer(),
		NewGeoCoordinatesRecognizer(),
	}
}
