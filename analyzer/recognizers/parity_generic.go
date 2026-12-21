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
//     version and variant checks are the gate.
//   - GeoCoordinatesRecognizer (GEO_COORDINATES): on for every language.
//     Presidio ships its version off; anonde turns it on because the one
//     notation with no evidence of its own, a bare decimal pair, is
//     hard-gated on a coordinate word nearby (see geo_coordinates.go).
//
// Both score 0.35: above the server's default threshold (0.30), below the
// pattern spans a UUID or a coordinate pair can sit inside (URL, email,
// SECRET) and below GLiNER's global threshold (0.40). GLiNER's lower
// per-class floors (ID and ORGANIZATION 0.30, PERSON 0.22) are not below
// it; see genUUIDScore.
func ParityGeneric() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUUIDRecognizer(),
		NewGeoCoordinatesRecognizer(),
	}
}
