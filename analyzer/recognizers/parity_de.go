package recognizers

import "github.com/anonde-io/anonde/analyzer"

// ParityDE returns the German ID recognizers added for Presidio parity.
// patternRecognizers() appends them, so every engine constructor picks them
// up. Entity types are Presidio's supported_entity strings. Checksum-validated
// recognizers need no context; format-only ones do (de_ids_common.go).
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
