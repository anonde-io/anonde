package recognizers

import (
	"context"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// DEDateContextRecognizer detects bare years (1900–2099) and partial dates
// (DD.MM. without a year) in German clinical text when a date-related keyword
// appears within deDateContextWindow chars before the candidate.
//
// Bare 4-digit numbers are too common in clinical text to emit
// unconditionally; they collide with lab values, dosages, document IDs.
// Partial dates collide with section numbers like "siehe 19.3.". The
// keyword window is the only defense against those false positives.
//
// Designed against GraSCCo_PHI, where bare-year PHI typically appears in
// surgical-history bullets ("Z.n. Apoplex 2002") and partial dates appear
// in date ranges ("vom 19.3. bis 22.3.2029").

var (
	// Bare 4-digit year; the surrounding context check decides if it's a date.
	deBareYearRE = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)

	// Partial date DD.MM.; day 1-31, month 1-12, mandatory trailing dot.
	// Overlaps with a full DD.MM.YYYY are resolved by the analyzer's conflict
	// pass (full match has a higher score and wins).
	dePartialDateRE = regexp.MustCompile(
		`\b(?:0?[1-9]|[12]\d|3[01])\.(?:0?[1-9]|1[0-2])\.`,
	)

	// Obfuscated / typo-perturbed date; adversarial corpora insert one
	// digit between month and year ("02.081.954" for "02.08.1954") or
	// produce other malformed DD.MMM.YYY shapes. Day still 1-31; the
	// month and year groups are loosened to {2,3} and {2,4} digits.
	// FP risk on German thousands-separated numbers ("12.345.678") is
	// real; that's why this is gated through the context window, never
	// emitted unconditionally.
	deObfuscatedDateRE = regexp.MustCompile(
		`\b(?:0?[1-9]|[12]\d|3[01])\.\d{2,3}\.\d{2,4}\b`,
	)

	// Time of day HH:MM, plus the adversarial-obfuscated form HHH:M
	// ("101:1" for "10:11", "185:7" for "18:57"). Hour 0-23 nominally
	// but extended to 0-299 to absorb the digit-shift perturbations
	// that adversarial_de produces. Context-gated; bare scores like
	// "5:0" in sports text or "1:2" in ratios will not match (hour
	// group needs at least 2 digits).
	deTimeOfDayRE = regexp.MustCompile(
		`\b\d{2,3}:\d{1,2}\b`,
	)
)

// Trigger phrases scanned in a lower-cased window before each candidate.
// Each entry is matched as a plain substring after lowercasing the text; so
// boundary characters (leading/trailing space) are significant. Avoid bare
// short words like "am" without surrounding spaces, since they would fire on
// any word ending in "am".
var deDateContextTriggers = []string{
	"z.n.", "st.p.", // Zustand nach / Status post (surgical history)
	"seit ", "vom ", "bis ", " ab ", // date-range prepositions
	" am ",
	"geb.", "geboren ", "jahrgang", "geburtsjahr",
	"erstdiagnose", "ed ", "ed.",
	"uicc", "ajcc", // oncology staging classifications
	"stadium ",
	"diagnose",
	"behandelt ", "behandlung",
	"aufnahme", "entlassung",
	"(* ", "* ", // German birth-marker asterisk: "* 1978"

	// Adversarial / general-prose date and time signals. "Datum",
	// "Uhrzeit", and "Zeit" anchor the obfuscated DD.MMM.YYY / HHH:M
	// shapes the adversarial_de corpus produces. Lowercased here because
	// the window match lowercases the text before substring lookup.
	"datum", "uhrzeit", " zeit ", "zeitpunkt",
	"kontaktnummer", "telefonkontakt",
}

const deDateContextWindow = 40 // chars before candidate scanned for triggers

// DEDateContextRecognizer is the concrete recognizer type. Constructed via
// NewDEDateContextRecognizer.
type DEDateContextRecognizer struct{}

// NewDEDateContextRecognizer builds the context-gated DE date recognizer.
func NewDEDateContextRecognizer() *DEDateContextRecognizer {
	return &DEDateContextRecognizer{}
}

// Name returns the recognizer name used in logs and conflict resolution.
func (r *DEDateContextRecognizer) Name() string { return "DEDateContextRecognizer" }

// SupportedEntities returns the entity types this recognizer can emit.
func (r *DEDateContextRecognizer) SupportedEntities() []string { return []string{"DATE_TIME"} }

// SupportedLanguages returns the languages this recognizer applies to.
func (r *DEDateContextRecognizer) SupportedLanguages() []string { return []string{"de"} }

// Analyze scans text for bare years and partial dates and emits each one
// whose preceding window contains a known date-context trigger.
func (r *DEDateContextRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	var out []analyzer.RecognizerResult

	tryEmit := func(start, end int, score float64) {
		// Cut the window from text, then lower-case it: slicing a
		// lower-cased copy of the whole text with these offsets reads the
		// wrong bytes, or panics, after a rune whose lower case has another
		// length ("GROẞE" -> "große").
		window := strings.ToLower(text[max(start-deDateContextWindow, 0):start])
		// Pass 1: explicit date-related triggers (highest confidence).
		for _, trig := range deDateContextTriggers {
			if strings.Contains(window, trig) {
				out = append(out, analyzer.RecognizerResult{
					Start:          start,
					End:            end,
					Score:          score,
					EntityType:     "DATE_TIME",
					RecognizerName: r.Name(),
				})
				return
			}
		}
		// Pass 2: medical-vocabulary context (lower confidence).
		// Catches patterns like "Polytrauma 1995", "Mamma-CA 2037",
		// "Pankreatitis 2022"; a year appearing right after a disease
		// or procedure name is almost always a date in clinical text.
		// We tokenise the lookback window on non-letter chars and
		// check whether any token is in the embedded medical vocab.
		fields := strings.FieldsFunc(window, func(r rune) bool {
			return !unicodeIsLetter(r)
		})
		for _, f := range fields {
			if len(f) < 3 { // skip single letters / short abbreviations
				continue
			}
			if _, ok := deClinicalContextSet[strings.ToLower(f)]; ok {
				out = append(out, analyzer.RecognizerResult{
					Start:          start,
					End:            end,
					Score:          score - 0.05, // slightly lower than keyword-anchored
					EntityType:     "DATE_TIME",
					RecognizerName: r.Name(),
				})
				return
			}
		}
	}

	for _, m := range deBareYearRE.FindAllStringIndex(text, -1) {
		tryEmit(m[0], m[1], 0.70)
	}
	for _, m := range dePartialDateRE.FindAllStringIndex(text, -1) {
		tryEmit(m[0], m[1], 0.80)
	}
	// Obfuscated dates score lower than clean ones; the clean
	// DD.MM.YYYY (from de_date_time's deDateNumericRE at 0.85) wins
	// the conflict resolver when both fire on a real date.
	for _, m := range deObfuscatedDateRE.FindAllStringIndex(text, -1) {
		tryEmit(m[0], m[1], 0.70)
	}
	// Times of day. Same context-gating: only emit when a date/time
	// trigger appears nearby. Score below dates so an unambiguous date
	// always wins the conflict pass.
	for _, m := range deTimeOfDayRE.FindAllStringIndex(text, -1) {
		tryEmit(m[0], m[1], 0.65)
	}
	return out, nil
}
