package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Owner: lane L5 (German ID recognizers) of the Presidio-parity work. Lane L5 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "de" prefix, because
// package recognizers is shared by five lanes.

// ParityDE returns the recognizers lane L5 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
// Entity types are Presidio's supported_entity strings for the matching
// files in presidio_analyzer/predefined_recognizers/country_specific/germany.
// All run for every language ("*"). Checksum-validated recognizers report
// without context; format-only ones need a context word (de_ids_common.go).
// The recognizers live in de_ids_*.go.
func ParityDE() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewDEIDCardRecognizer(),          // DE_ID_CARD
		NewDEPassportRecognizer(),        // DE_PASSPORT
		NewDESocialSecurityRecognizer(),  // DE_SOCIAL_SECURITY
		NewDEHealthInsuranceRecognizer(), // DE_HEALTH_INSURANCE
		NewDEVATIDRecognizer(),           // DE_VAT_ID
		NewDELANRRecognizer(),            // DE_LANR
		NewDEBSNRRecognizer(),            // DE_BSNR
		NewDETaxNumberRecognizer(),       // DE_TAX_NUMBER
		NewDEKFZRecognizer(),             // DE_KFZ
		NewDEHandelsregisterRecognizer(), // DE_HANDELSREGISTER
		NewDEFuehrerscheinRecognizer(),   // DE_FUEHRERSCHEIN
	}
}
