package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Philippine identifiers. None has a published check-digit algorithm, so all
// three are format-only and context-gated. Context words are English plus the
// Filipino/Spanish "pasaporte".

// NewPHPassportRecognizer detects Philippine passport numbers (PH_PASSPORT).
//
// Source: Wikipedia "Philippine passport": passports issued after
// 15 August 2016 have a letter, seven digits and a letter (P1234567A); those
// issued from 2005 have two letters and seven digits (EB1234567). Keesing
// Documentchecker, via the Immigration and Refugee Board of Canada (ecoi.net
// 2010165), confirms "7 digits preceded by 2 letters" for the older booklet.
// No Department of Foreign Affairs page was reachable. Pre-2005 numbers (two
// letters, six digits) have expired and are not covered.
//
// Context-gated; score 0.45 (0.8 boosted).
func NewPHPassportRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"PHPassportRecognizer",
		"PH_PASSPORT",
		[]string{"*"},
		[][2]any{
			{`\b[A-Z]\d{7}[A-Z]\b`, 0.45}, // since 15 Aug 2016
			{`\b[A-Z]{2}\d{7}\b`, 0.45},   // 2005-2016
		},
		[]string{
			"passport", "passport number", "passport no", "philippine passport",
			"philippines passport", "travel document", "dfa",
			"pasaporte", "numero ng pasaporte",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewPHTINRecognizer detects Philippine Taxpayer Identification Numbers
// (PH_TIN).
//
// Sources: BIR Revenue Memorandum Circular 58-91 (8 July 1991): "the new,
// unique TIN will consist of 9-digit numeric code", the first digit 0 for a
// corporation and 1-9 for individuals, and "the 9th digit will be a check
// digit"; its algorithm (RMO 23-91 Annex A) is not published, so it is not
// checked. A branch code follows: three digits (000 for the head office),
// widened to five digits in tax returns by RMC 36-2026.
//
// Printed NNN-NNN-NNN, NNN-NNN-NNN-NNN or NNN-NNN-NNN-NNNNN (hyphens or
// spaces), or bare 9, 12 or 14 digits. Context-gated; score 0.45 (0.8
// boosted), below PH_UMID (0.85 boosted) on a shared bare 12-digit run.
// "BIR" gates only in a phrase: alone it is also the Turkish word for "one".
func NewPHTINRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"PHTINRecognizer",
		"PH_TIN",
		[]string{"*"},
		[][2]any{
			{`\b\d{3}[ \-]\d{3}[ \-]\d{3}(?:[ \-]\d{3}(?:\d{2})?)?\b`, 0.45},
			{`\b\d{9}(?:\d{3}(?:\d{2})?)?\b`, 0.45},
		},
		[]string{
			"tin", "tin number", "tin no", "taxpayer identification number",
			"taxpayer id", "tax identification number", "tax id", "bir tin",
			"bir registered", "bir-registered", "bir registration", "bir form",
			"bureau of internal revenue", "rdo", "revenue district office",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}

// NewPHUMIDRecognizer detects the Common Reference Number printed on the
// Philippine Unified Multi-Purpose ID card (PH_UMID).
//
// Sources: SSS "My.SSS Member Registration Guide" (May 2022), whose sample
// "CRN Number" is twelve digits printed NNNN-NNNNNNN-N; the
// UMID card is issued under Executive Order 420 (2005) by SSS and GSIS.
// Microsoft Purview "Philippines unified multi-purpose ID number" states no
// checksum. Context-gated; score 0.5 (0.85 boosted).
func NewPHUMIDRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"PHUMIDRecognizer",
		"PH_UMID",
		[]string{"*"},
		[][2]any{
			{`\b\d{4}[ \-]\d{7}[ \-]\d\b`, 0.5},
			{`\b\d{12}\b`, 0.5},
		},
		[]string{
			"umid", "umid number", "umid card", "unified multi-purpose id",
			"unified multipurpose id", "crn", "common reference number",
			"sss", "gsis",
		},
	)
	r.RequireContext = true
	return intlbGuarded{intlbSingle(r)}
}
