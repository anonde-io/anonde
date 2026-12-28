package recognizers

import "github.com/anonde-io/anonde/analyzer"

// Philippine identifiers. None has a published check digit, so all three are
// format-only and context-gated.

// NewPHPassportRecognizer detects Philippine passport numbers (PH_PASSPORT).
//
// Source: Wikipedia "Philippine passport": P1234567A since 2016-08-15,
// EB1234567 from 2005. Older six-digit numbers have expired.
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

// NewPHTINRecognizer detects Philippine Taxpayer Identification Numbers (PH_TIN).
//
// Source: BIR RMC 58-91: nine digits plus a branch code (three digits, five
// per RMC 36-2026). A grouped four-digit branch is matched too, so such a run
// is one finding and not a partial one. The check-digit algorithm is
// unpublished, so none is applied.
// Scored below PH_UMID on a shared bare 12-digit run.
// "BIR" gates only in a phrase: alone it is also the Turkish word for "one".
func NewPHTINRecognizer() analyzer.EntityRecognizer {
	r := NewValidatedRecognizer(
		"PHTINRecognizer",
		"PH_TIN",
		[]string{"*"},
		[][2]any{
			{`\b\d{3}[ \-]\d{3}[ \-]\d{3}(?:[ \-]\d{3,5})?\b`, 0.45},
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

// NewPHUMIDRecognizer detects the UMID Common Reference Number (PH_UMID),
// twelve digits printed NNNN-NNNNNNN-N.
//
// Source: SSS member registration guide (2022). Microsoft Purview states no
// checksum.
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
