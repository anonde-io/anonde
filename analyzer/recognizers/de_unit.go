package recognizers

import (
	"context"
	"regexp"

	"github.com/anonde-io/anonde/analyzer"
)

// German flat and floor designations complete a street address and are
// printed on their own, after the street line or in a letter's reference
// block:
//
//	Einheit: 101        Whg. 12        Wohnung Nr. 3
//	1. OG links         3. Stock rechts        2. Etage
//
// Only the value is emitted, so the label stays readable. OCR often reads
// the O of "OG" as a zero ("01.0G LINKS"), so both are accepted.
//
// "Einheit" is also a unit of measure: a count before it ("1 Einheit: 8-10
// g Alkohol") or a range after the value marks a measure, not a flat.
var (
	deUnitRE = regexp.MustCompile(
		`\b(?:Einheit|Whg\.|Wohnung[ \t]+Nr\.)[ \t]*:?[ \t]*(\d{1,4}[a-zA-Z]?)\b`,
	)
	deCountBeforeRE = regexp.MustCompile(`\d[ \t]*$`)
	deRangeAfterRE  = regexp.MustCompile(`^[ \t]*[-–][ \t]*\d`)
	deFloorRE       = regexp.MustCompile(
		`\b(\d{1,2}\.[ \t]?(?:[O0]G|Obergeschoss|Etage|Stock)\b` +
			`(?:[ \t]+(?:links|rechts|mitte|Links|Rechts|Mitte|LINKS|RECHTS|MITTE)\b)?)`,
	)
)

// DEUnitRecognizer detects the flat number and floor of a German address.
type DEUnitRecognizer struct{}

// NewDEUnitRecognizer constructs the recognizer.
func NewDEUnitRecognizer() *DEUnitRecognizer { return &DEUnitRecognizer{} }

// Name returns the recognizer name used in logs and conflict resolution.
func (r *DEUnitRecognizer) Name() string { return "DEUnitRecognizer" }

// SupportedEntities returns the entity types this recognizer emits: the
// flat and floor are part of the street address.
func (r *DEUnitRecognizer) SupportedEntities() []string { return []string{"STREET_ADDRESS"} }

// SupportedLanguages returns the languages this recognizer applies to.
func (r *DEUnitRecognizer) SupportedLanguages() []string { return []string{"de"} }

// Analyze emits the value of every flat or floor designation in text.
func (r *DEUnitRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var out []analyzer.RecognizerResult
	for _, re := range []*regexp.Regexp{deUnitRE, deFloorRE} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if re == deUnitRE && (deCountBeforeRE.MatchString(text[:m[0]]) || deRangeAfterRE.MatchString(text[m[3]:])) {
				continue
			}
			out = append(out, analyzer.RecognizerResult{
				Start:          m[2],
				End:            m[3],
				Score:          0.80,
				EntityType:     "STREET_ADDRESS",
				RecognizerName: r.Name(),
			})
		}
	}
	return out, nil
}
