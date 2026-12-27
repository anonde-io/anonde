package config

import (
	"context"
	"regexp"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// fileRecognizer is a custom recognizer from a recognizer config file.
type fileRecognizer struct {
	name      string
	entity    string
	languages []string
	patterns  []filePattern
	context   []string
	// deny follows recognizers.NewDenyListRecognizer's matching rules; nil without a deny_list.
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

// ContextKeywords implements analyzer.ContextProvider. Keywords merge per
// entity type, so they also boost other recognizers' findings of that type.
func (r *fileRecognizer) ContextKeywords() map[string][]string {
	if len(r.context) == 0 {
		return nil
	}
	return map[string][]string{r.entity: append([]string(nil), r.context...)}
}

// Analyze reports every pattern match and deny-list hit. Zero-length matches
// (e.g. a lone \b) are skipped: they would anonymize nothing.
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

// namedOnly lets modelBacked ask the analyzer how it classifies a bare name.
type namedOnly string

func (n namedOnly) Name() string                 { return string(n) }
func (n namedOnly) SupportedEntities() []string  { return nil }
func (n namedOnly) SupportedLanguages() []string { return nil }
func (n namedOnly) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}
