package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Owner: lane L9 (generic types) of the Presidio-parity work. Lane L9 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "gen" prefix, because
// package recognizers is shared by five lanes.

// ParityGeneric returns the recognizers lane L9 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go. Until the lane lands it returns nil
// and the default engine is unchanged.
func ParityGeneric() []analyzer.EntityRecognizer {
	return nil
}
