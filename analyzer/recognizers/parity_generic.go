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
//   - UUIDRecognizer (UUID): on for every language, like Presidio. The
//     version and variant checks are the gate; the score sits below every
//     wider span a UUID can hide in (see genUUIDScore).
//   - GeoCoordinatesRecognizer (GEO_COORDINATES): on for every language.
//     Presidio ships its version off; anonde turns it on because the one
//     notation with no evidence of its own, a bare decimal pair, is
//     hard-gated on a coordinate word nearby (see geo_coordinates.go).
func ParityGeneric() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUUIDRecognizer(),
		NewGeoCoordinatesRecognizer(),
	}
}
