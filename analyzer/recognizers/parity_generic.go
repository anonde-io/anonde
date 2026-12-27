package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Owner: lane L9 (generic types) of the Presidio-parity work. Lane L9 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "gen" prefix, because
// package recognizers is shared by five lanes.

// ParityGeneric returns the recognizers lane L9 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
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
