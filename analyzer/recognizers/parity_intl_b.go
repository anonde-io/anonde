package recognizers

import (
	"context"
	"sort"

	"github.com/anonde-io/anonde/analyzer"
)

// Owner: lane L8 (international set B) of the Presidio-parity work. Lane L8 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "intlb" prefix, because
// package recognizers is shared by five lanes.

// ParityIntlB returns the recognizers lane L8 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
// Enablement follows the plan's D5 default (anonde deliberately differs from
// Presidio, which ships its ZA set disabled): a recognizer whose finding is
// proven by a published checksum runs on every document; a format-only
// recognizer keeps a match only when one of its context keywords sits nearby
// (RequireContext). In this lane only ZA_ID_NUMBER (date, citizenship digit,
// Luhn) and the unambiguous +27 / 0027 forms of ZA phone numbers run
// context-free. KR_BRN, KR_FRN and NG_NIN are gated too: their issuers
// publish no check-digit algorithm (NTS), none was reachable (KR FRN), or
// state the number is random (NIMC). ZA_INCOME_TAX_NUMBER has a SARS-published
// Luhn check but a bare ten-digit surface, so like US_NPI it needs both.
//
// Every recognizer here is registered for language "*": the context gate, not
// the language, is the precision guard, and the server's language detection
// only ever answers "de", "en" or "" (so a "ko"-only recognizer would never run
// on an auto-detected Korean document).
//
// Scores. Every score is a multiple of 0.05, so the bench's NER canary (which
// counts non-round scores as model-attributable) never mistakes these pattern
// findings for NER output. Gated recognizers keep their base score at or
// below 0.6, so the +0.35 context boost lands at or below 0.95 and never ties
// a checksum-proven 1.0 from another recognizer on the same span. The overlap
// choices (who wins a shared surface) are pinned in parity_intl_b_test.go.
func ParityIntlB() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		// South Korea (KR_RRN already ships in kr_rrn.go).
		NewKRBRNRecognizer(),
		NewKRFRNRecognizer(),
		NewKRDriverLicenseRecognizer(),
		NewKRPassportRecognizer(),

		// Nigeria.
		NewNGNINRecognizer(),
		NewNGVehicleRegistrationRecognizer(),

		// Philippines.
		NewPHPassportRecognizer(),
		NewPHTINRecognizer(),
		NewPHUMIDRecognizer(),

		// South Africa.
		NewZAIDNumberRecognizer(),
		NewZAPassportRecognizer(),
		NewZAIncomeTaxNumberRecognizer(),
		NewZAVATNumberRecognizer(),
		NewZADriverLicenseRecognizer(),
		NewZACompanyRegistrationRecognizer(),
		NewZATrafficRegisterNumberRecognizer(),
		NewZALicensePlateRecognizer(),
		NewZAPhoneRecognizer(),
	}
}

// intlbTieredRecognizer is one named recognizer assembled from several
// validatedRecognizer tiers that share an entity type and a context list but
// differ in gating or validation. ZA phone numbers are the main case: the
// unambiguous +27 / 0027 tier runs context-free while the national tier keeps
// a match only next to a phone word. ZA plates use two tiers so that only the
// town-code shapes carry the "at least three digits" validator.
//
// Each tier is a plain validatedRecognizer, so the regex, Validate and
// RequireContext semantics are exactly the shared ones in regional.go. The
// wrapper only merges the tiers' findings: on an identical span it keeps the
// highest score, and it stamps every finding with its own name and entity.
type intlbTieredRecognizer struct {
	name      string
	entity    string
	languages []string
	context   []string
	tiers     []*validatedRecognizer

	// notFollowedByDigits drops a finding that runs straight into another
	// digit group (one optional space or hyphen, then a digit), so the head
	// of a longer number is not reported as this entity. Only for shapes
	// that never continue into more digits, such as licence plates.
	notFollowedByDigits bool
}

// intlbTier builds one tier. The tier inherits the parent's name, entity,
// languages and context keywords, so RequireContext gates on the same words
// the engine's context boost uses.
func intlbTier(parent *intlbTieredRecognizer, patterns [][2]any, normalize func(string) string, validate func(string) (bool, float64), requireContext bool) *validatedRecognizer {
	t := NewValidatedRecognizer(parent.name, parent.entity, parent.languages, patterns, parent.context)
	t.Normalize = normalize
	t.Validate = validate
	t.RequireContext = requireContext
	return t
}

func (r *intlbTieredRecognizer) Name() string                 { return r.name }
func (r *intlbTieredRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *intlbTieredRecognizer) SupportedLanguages() []string { return r.languages }

// ContextKeywords implements analyzer.ContextProvider.
func (r *intlbTieredRecognizer) ContextKeywords() map[string][]string {
	if len(r.context) == 0 {
		return nil
	}
	return map[string][]string{r.entity: r.context}
}

// Analyze runs every tier and merges their findings.
func (r *intlbTieredRecognizer) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	type span struct{ s, e int }
	best := map[span]analyzer.RecognizerResult{}
	for _, t := range r.tiers {
		res, err := t.Analyze(ctx, text, entities, language)
		if err != nil {
			return nil, err
		}
		for _, f := range res {
			k := span{f.Start, f.End}
			if cur, ok := best[k]; !ok || f.Score > cur.Score {
				best[k] = f
			}
		}
	}
	if len(best) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(best))
	for _, f := range best {
		if r.notFollowedByDigits && intlbDigitsFollow(text, f.End) {
			continue
		}
		f.RecognizerName = r.name
		f.EntityType = r.entity
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].End < out[j].End
	})
	return out, nil
}

// intlbDigitsFollow reports whether text continues at byte end with a digit,
// directly or after one space or hyphen.
func intlbDigitsFollow(text string, end int) bool {
	if end < len(text) && (text[end] == ' ' || text[end] == '-') {
		end++
	}
	return end < len(text) && text[end] >= '0' && text[end] <= '9'
}

// intlbDigits keeps only the ASCII digits of s. Used as a Normalize hook where
// an identifier may be printed with spaces, hyphens, dots or slashes.
func intlbDigits(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

// intlbAlnumUpper keeps only ASCII letters and digits of s, upper-cased.
// Used for plates and other mixed identifiers printed with separators.
func intlbAlnumUpper(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'A' && c <= 'Z':
			b = append(b, c)
		case c >= 'a' && c <= 'z':
			b = append(b, c-'a'+'A')
		}
	}
	return string(b)
}

// intlbValidDate reports whether yy/mm/dd (two-digit year) is a real calendar
// date in either the 1900s or the 2000s. Feb 29 is accepted when the year is a
// leap year in either century; for a two-digit year that is exactly yy%4 == 0
// (1900 is not a leap year but 2000 is, so yy == 0 qualifies through 2000).
// Deliberately time-independent: no "not in the future" check, so a finding
// never flips with the wall clock.
func intlbValidDate(yy, mm, dd int) bool {
	if yy < 0 || yy > 99 || mm < 1 || mm > 12 || dd < 1 {
		return false
	}
	days := [13]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	last := days[mm]
	if mm == 2 && yy%4 == 0 {
		last = 29
	}
	return dd <= last
}

// intlbAtoi2 parses the two ASCII digits at s[i:i+2]. The caller guarantees
// they are digits.
func intlbAtoi2(s string, i int) int {
	return int(s[i]-'0')*10 + int(s[i+1]-'0')
}
