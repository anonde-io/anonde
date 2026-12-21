package config

import (
	"context"
	"regexp"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// fileRecognizer is a custom recognizer defined in a recognizer config
// file: regex patterns and/or a deny list, emitting one entity type.
type fileRecognizer struct {
	name      string
	entity    string
	languages []string
	patterns  []filePattern
	context   []string
	// deny matches the deny-list terms with the rules of
	// recognizers.NewDenyListRecognizer: case-insensitive, whole word on
	// a side where the term starts or ends with an ASCII word character.
	// Nil without a deny_list.
	deny      *recognizers.DenyListRecognizer
	denyScore float64
}

type filePattern struct {
	name  string
	re    *regexp.Regexp
	score float64
}

var (
	_ analyzer.EntityRecognizer = (*fileRecognizer)(nil)
	_ analyzer.ContextProvider  = (*fileRecognizer)(nil)
)

func (r *fileRecognizer) Name() string { return r.name }

func (r *fileRecognizer) SupportedEntities() []string { return []string{r.entity} }

func (r *fileRecognizer) SupportedLanguages() []string {
	return append([]string(nil), r.languages...)
}

// ContextKeywords implements analyzer.ContextProvider. The engine merges
// keywords per entity type, so these words also boost other recognizers'
// findings of the same entity type, as built-in context words do.
func (r *fileRecognizer) ContextKeywords() map[string][]string {
	if len(r.context) == 0 {
		return nil
	}
	return map[string][]string{r.entity: append([]string(nil), r.context...)}
}

// Analyze reports every pattern match and deny-list hit. Zero-length
// matches are skipped: a regex like \b can match nothing at a position,
// and a zero-length finding would anonymize nothing while looking like a
// detection.
func (r *fileRecognizer) Analyze(ctx context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var out []analyzer.RecognizerResult
	for _, p := range r.patterns {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, m := range p.re.FindAllStringIndex(text, -1) {
			if m[0] == m[1] {
				continue
			}
			out = append(out, analyzer.RecognizerResult{
				Start:          m[0],
				End:            m[1],
				Score:          p.score,
				EntityType:     r.entity,
				RecognizerName: r.name,
			})
		}
	}
	if r.deny != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hits, err := r.deny.Analyze(ctx, text, nil, "")
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if h.Start == h.End {
				continue
			}
			h.Score = r.denyScore
			h.EntityType = r.entity
			h.RecognizerName = r.name
			out = append(out, h)
		}
	}
	return out, nil
}

// namedOnly is a recognizer that has only a name. modelBackedName uses it
// to ask the analyzer how it would classify a name.
type namedOnly string

func (n namedOnly) Name() string                 { return string(n) }
func (n namedOnly) SupportedEntities() []string  { return nil }
func (n namedOnly) SupportedLanguages() []string { return nil }
func (n namedOnly) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}
