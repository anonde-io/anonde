package recognizers

import (
	"context"
	"regexp"

	"github.com/anonde-io/anonde/analyzer"
)

// German street-address patterns. Real GraSCCo examples:
//
//	Friesische Str. 21 a       adjective + Str. + number (+ letter)
//	Rote Str. 3                adjective + Str. + number
//	Kantstraße. 21 a           compound + straße + number
//	Gartenpfad 44              compound + pfad + number
//	Sauerbruchplatz 8          compound + platz + number
//	Hauptstr. 8                compound + str. + number
//	Florgasse 2                compound + gasse + number
//	Korekamp 15                compound + kamp + number
//	Am Hasenstall              Am + capitalized place (often no number)
//
// Two regexes capture the structural shapes; emitting at LOCATION matches
// the gold's LOCATION_STREET canonical label.

// Two regex shapes, tuned for high precision on clinical text:
//
//  1. Compound (single word); only high-specificity lowercase suffixes
//     (-straße, -str., -pfad, -gasse, -allee, -platz, -kamp). Lowercase
//     "-weg", "-gang", "-ring", "-steig" are deliberately omitted because
//     they collide with common clinical words ("Vorgang", "Anstieg",
//     "Ohrring", "Vorweg").
//
//  2. Separated (with whitespace); any capitalized street suffix
//     including Str., Weg, Ring, etc. The space-then-Capital form rarely
//     occurs accidentally in clinical prose.
//
// The preposition form ("Am Bauch", "Im Bett") is deliberately excluded
// because it fires constantly in clinical text on anatomical and
// procedural references.
var (
	// Compound, single-token: Hauptstr., Florgasse, Sauerbruchplatz, ...
	deStreetCompoundRE = regexp.MustCompile(
		`\b[A-ZÄÖÜ][a-zäöüß-]{2,30}` + // stem ≥3 chars to reduce noise
			`(?:stra(?:ß|ss)e|str\.|pfad|gasse|allee|platz|kamp)` +
			`(?:\s+\d{1,4}\s?[a-z]?)?\b`,
	)

	// Compound -weg / -ring / -steig / -gang form, MANDATORY house-number
	// suffix. These suffixes are individually deliberately excluded from
	// the no-number compound form (they collide with clinical words,
	// Vorgang, Anstieg, Vorweg, Ohrring). Requiring a trailing 1-4 digit
	// number with optional letter ("12 a") restores recall on legal /
	// finance / general-prose addresses while keeping clinical text safe.
	deStreetCompoundNumberedRE = regexp.MustCompile(
		`\b[A-ZÄÖÜ][a-zäöüß-]{2,30}` +
			`(?:weg|ring|steig|gang|chaussee|promenade)` +
			`\s+\d{1,4}\s?[a-z]?\b`,
	)

	// -damm, -wall, -deich, -ufer, -stieg and -twiete end street names too
	// (Ballindamm 15, Holstenwall 4, Schiffbauerdamm 6). They need a house
	// number, since "Damm" alone is also the perineum in clinical text, and
	// the number has at most three digits, so a surname with a year
	// ("Steinwall 2005" in a citation) does not match.
	deStreetCompoundShortNumberedRE = regexp.MustCompile(
		`\b[A-ZÄÖÜ][a-zäöüß-]{2,30}` +
			`(?:damm|wall|deich|ufer|stieg|twiete)` +
			`\s+\d{1,3}\s?[a-z]?\b`,
	)

	// Separated, two-token: "Friesische Str. 21", "Rote Allee 5", etc.
	deStreetSeparatedRE = regexp.MustCompile(
		`\b[A-ZÄÖÜ][a-zäöüß-]{2,30}\s+` +
			`(?:Stra(?:ß|ss)e|Str\.|Weg|Platz|Pfad|Gasse|Kamp|Allee|Ring|Promenade|Steig|Gang|Chaussee)` +
			`\.?` +
			`(?:\s+\d{1,4}\s?[a-z]?)?\b`,
	)

	// Preposition form: "Am Rathaus 138", "Im Tal 12", "An der Mühle 3".
	// Common German address shape where the street name is a place rather
	// than a -straße compound. MANDATORY trailing house number; without
	// it the clinical-text collisions are constant ("Am Bauch", "Im Bett",
	// "An der Niere"). With a 1-4-digit number the FP risk drops sharply.
	deStreetPrepNumberedRE = regexp.MustCompile(
		`\b(?:Am|Im|An\s+der|An\s+den)\s+[A-ZÄÖÜ][a-zäöüß-]{2,30}` +
			`(?:\s+[A-ZÄÖÜ][a-zäöüß-]+){0,2}` +
			`\s+\d{1,4}\s?[a-z]?\b`,
	)
)

// The rest of a house number after the one a pattern matched.
var (
	// The match ends on a house number: digits and an optional letter.
	deHouseNumberEndRE = regexp.MustCompile(`\d[ \t]?[a-z]?$`)
	// A range or pair on the same line: "12-14", "12 – 14", "21+23",
	// "5/7", "3 & 5". The second number has at most three digits, so a
	// year range ("2021–2024") after a false match does not grow it.
	deHouseNumberRangeRE = regexp.MustCompile(`^[ \t]?[-–+/&][ \t]?\d{1,3}[a-z]?\b`)
	// The second number of a "range" that is really an amount or a date:
	// "12 -3.729,88", "12 - 3,50".
	deDecimalRestRE = regexp.MustCompile(`^[.,]\d`)
	// Digits between the number and a postal code on the same line,
	// such as the end of a number OCR split in two: "21+2 3, 12345".
	// The pattern may already have taken the space after the number.
	deDigitsBeforePostalCodeRE = regexp.MustCompile(`^([ \t]*\d{1,3})[ \t]*,?[ \t]*\d{5}\b`)
)

// DEStreetRecognizer detects German street-address spans.
// Emits STREET_ADDRESS; distinct from LOCATION so downstream operators
// can redact street + number while preserving city information.
type DEStreetRecognizer struct{ *PatternRecognizer }

// Analyze runs the street patterns and extends each match that ends on a
// house number over the rest of the number: the second number of a range
// or pair, and any digits left before a postal code on the same line.
// Without this, "Musterstraße 12-14" kept "-14" visible.
func (r *DEStreetRecognizer) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	res, err := r.PatternRecognizer.Analyze(ctx, text, entities, language)
	for i := range res {
		res[i].End = extendHouseNumber(text, res[i].Start, res[i].End)
	}
	return res, err
}

// extendHouseNumber returns where the house number of the street match
// text[start:end] really ends.
func extendHouseNumber(text string, start, end int) int {
	if !deHouseNumberEndRE.MatchString(text[start:end]) {
		return end
	}
	if m := deHouseNumberRangeRE.FindStringIndex(text[end:]); m != nil && !deDecimalRestRE.MatchString(text[end+m[1]:]) {
		end += m[1]
	}
	if m := deDigitsBeforePostalCodeRE.FindStringSubmatchIndex(text[end:]); m != nil {
		end += m[3]
	}
	return end
}

// NewDEStreetRecognizer returns the German street recognizer.
func NewDEStreetRecognizer() *DEStreetRecognizer {
	return &DEStreetRecognizer{NewPatternRecognizerWithContext(
		"DEStreetRecognizer",
		[]string{"STREET_ADDRESS"},
		[]string{"de"},
		[]namedPattern{
			{re: deStreetCompoundRE, score: 0.80},
			{re: deStreetCompoundNumberedRE, score: 0.82},
			{re: deStreetCompoundShortNumberedRE, score: 0.82},
			{re: deStreetSeparatedRE, score: 0.85},
			{re: deStreetPrepNumberedRE, score: 0.80},
		},
		[]string{
			"anschrift", "adresse", "wohnhaft", "wohnort",
			"hausarzt", "patient",
		},
	)}
}
