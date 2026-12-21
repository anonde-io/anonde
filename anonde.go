// Package anonde provides a Go implementation of the PII detection and
// anonymization pipeline inspired by Microsoft Presidio.
package anonde

import (
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
	"github.com/anonde-io/anonde/anonymizer"
)

// patternRecognizers returns the slice of non-NER recognizers shared by all engines.
//
// Recognizers are grouped by region. Adding a new region: append below the
// existing block and add a one-line comment delimiter.
func patternRecognizers() []analyzer.EntityRecognizer {
	recs := []analyzer.EntityRecognizer{
		// Generic / international
		recognizers.NewEmailRecognizer(),
		recognizers.NewPhoneRecognizer(),
		recognizers.NewCreditCardRecognizer(),
		recognizers.NewIBANRecognizer(),
		recognizers.NewIPAddressRecognizer(),
		recognizers.NewMACAddressRecognizer(),
		recognizers.NewURLRecognizer(),
		recognizers.NewCryptoRecognizer(),
		recognizers.NewSecretRecognizer(),
		recognizers.NewDateTimeRecognizer(),
		// Curated closed-list ORGANIZATION gazetteer (AI vendors + major
		// tech). Fills the GLiNER recall gap on coined AI-era brands that
		// carry no org prior (OpenAI/Anthropic/Claude score zero even at
		// threshold 0.01). Language "*"; a real GLiNER org span still wins
		// via the NER-preference rule.
		recognizers.NewWellKnownOrgRecognizer(),

		// United States / English-language clinical
		recognizers.NewUSSocialSecurityRecognizer(),
		recognizers.NewUSPassportRecognizer(),
		recognizers.NewUSBankRecognizer(),
		recognizers.NewUSDriverLicenseRecognizer(),
		recognizers.NewUSITINRecognizer(),
		recognizers.NewUSZipRecognizer(),
		recognizers.NewMedicalLicenseRecognizer(),
		// US healthcare identifiers (Tier 1): checksum/format-gated, so
		// safe always-on like credit_card. Presidio issue #2136 gap.
		recognizers.NewUSNPIRecognizer(),
		recognizers.NewUSDEARecognizer(),
		recognizers.NewUSMBIRecognizer(),
		recognizers.NewENAnomalyRecognizer(),
		recognizers.NewENOrganizationRecognizer(),
		recognizers.NewENStreetRecognizer(),
		recognizers.NewENPersonRecognizer(),

		// Cross-language structured PII
		recognizers.NewSocialHandleRecognizer(),
		recognizers.NewUsernameRecognizer(),

		// Romance-language streets (Italian / French / Spanish). German
		// streets live with the DE block below; English under the US/EN
		// block above.
		recognizers.NewFRStreetRecognizer(),
		recognizers.NewITStreetRecognizer(),
		recognizers.NewESStreetRecognizer(),

		// United Kingdom
		recognizers.NewUKNHSRecognizer(),
		recognizers.NewUKNINORecognizer(),

		// Italy
		recognizers.NewITFiscalCodeRecognizer(),
		recognizers.NewITDriverLicenseRecognizer(),
		recognizers.NewITVATCodeRecognizer(),
		recognizers.NewITPassportRecognizer(),
		recognizers.NewITIdentityCardRecognizer(),

		// Spain
		recognizers.NewESNIFRecognizer(),
		recognizers.NewESNIERecognizer(),

		// Australia
		recognizers.NewAUABNRecognizer(),
		recognizers.NewAUACNRecognizer(),
		recognizers.NewAUTFNRecognizer(),
		recognizers.NewAUMedicareRecognizer(),

		// India
		recognizers.NewINPANRecognizer(),
		recognizers.NewINAadhaarRecognizer(),
		recognizers.NewINVehicleRegistrationRecognizer(),
		recognizers.NewINVoterRecognizer(),
		recognizers.NewINPassportRecognizer(),

		// Poland
		recognizers.NewPLPESELRecognizer(),

		// Singapore
		recognizers.NewSGNRICRecognizer(),
		recognizers.NewSGUENRecognizer(),

		// Finland
		recognizers.NewFIPersonalIdentityCodeRecognizer(),

		// Korea
		recognizers.NewKRRRNRecognizer(),

		// Romania.
		// Money values intentionally NOT included; user policy says
		// monetary amounts (fine values, line-item amounts on
		// receipts/invoices/garnishment notices) are not PII. The
		// Romanian MoneyRecognizer is still defined in ro_patterns.go
		// for callers who want it, but it's omitted from the default
		// kernel.
		recognizers.NewRomanianPhoneRecognizer(),
		recognizers.NewRomanianCNPRecognizer(),
		recognizers.NewRomanianVehicleRegRecognizer(),
		recognizers.NewRomanianTreasuryAccountRecognizer(),
		recognizers.NewRomanianStreetRecognizer(),
		recognizers.NewRomanianObservationRecognizer(),
		recognizers.NewTimeOfDayRecognizer(),

		// Germany
		recognizers.NewDEDateTimeRecognizer(),
		recognizers.NewDEDateContextRecognizer(),
		recognizers.NewDEPhoneRecognizer(),
		recognizers.NewDEPostalCodeRecognizer(),
		recognizers.NewDEStreetRecognizer(),
		recognizers.NewDEUnitRecognizer(),
		recognizers.NewDESteuerIDRecognizer(),
		recognizers.NewDEAgeRecognizer(),
		recognizers.NewDEPlaceRecognizer(),
		recognizers.NewDEClinicalIDRecognizer(),
		recognizers.NewDEOrganizationRecognizer(),
		recognizers.NewDELegalFinanceOrgRecognizer(),
		recognizers.NewBICRecognizer(),
		recognizers.NewISINRecognizer(),
		recognizers.NewDEProfessionRecognizer(),
		recognizers.NewDEAnomalyRecognizer(),
	}

	// Per-region hooks, one file each in analyzer/recognizers/parity_*.go.
	// Appended after the block above so the existing registration order is
	// unchanged. Registration order does not settle exact ties (same span,
	// score and length): recognizers run concurrently, and SortResults breaks
	// such ties by validated-structured recognizer first, then entity type,
	// then recognizer name.
	recs = append(recs, recognizers.ParityDE()...)
	recs = append(recs, recognizers.ParityUKUS()...)
	recs = append(recs, recognizers.ParityIntlA()...)
	recs = append(recs, recognizers.ParityIntlB()...)
	recs = append(recs, recognizers.ParityGeneric()...)
	return recs
}

// DefaultAnalyzerEngine returns an AnalyzerEngine with all pattern recognizers
// and **no** NER. This is the zero-dependency, no-model-download path,
// fastest, smallest binary footprint, but PERSON / LOCATION / ORGANIZATION
// will not be detected.
//
// For NER, use DefaultAnalyzerEngineWithGLiNERConfig (in-process ONNX,
// recommended).
func DefaultAnalyzerEngine() *analyzer.AnalyzerEngine {
	registry := analyzer.NewRecognizerRegistry()
	registry.Add(patternRecognizers()...)
	return analyzer.NewAnalyzerEngine(registry)
}

// DefaultAnalyzerEngineWithGLiNERConfig wires a Go-native GLiNER recognizer
// for in-process open-set NER.
//
// Build-tagged: the real implementation lives in ner_on.go and only
// compiles with `-tags ner`. The default build uses ner_off.go, which
// log.Fatalfs on call. This keeps the GLiNER transitive dependency graph
// (onnxruntime-go, tokenizers, …) out of patterns-only builds.

// DefaultAnonymizerEngine returns a new AnonymizerEngine.
func DefaultAnonymizerEngine() *anonymizer.AnonymizerEngine {
	return anonymizer.NewAnonymizerEngine()
}
