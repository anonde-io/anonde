package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Owner: lane L8 (international set B) of the Presidio-parity work. Lane L8 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "intlb" prefix, because
// package recognizers is shared by five lanes.

// ParityIntlB returns the recognizers lane L8 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go. Until the lane lands it returns nil
// and the default engine is unchanged.
func ParityIntlB() []analyzer.EntityRecognizer {
	return nil
}
