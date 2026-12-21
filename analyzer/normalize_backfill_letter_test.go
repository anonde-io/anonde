package analyzer_test

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// The normalization pass back-fills a shadow finding's stretches that no
// kept finding covers. A stretch with no letter or digit (here a "." between
// two IP findings, beside a zero-width non-joiner) is not PII: as a finding
// it would become a token and take the "." out of the text.
func TestNormalization_BackfillNeedsLetterOrDigit(t *testing.T) {
	text := "ip 240.252.\u200c157.112.10.0.0.1 ok"
	res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language: "en", ScoreThreshold: 0.3, RemoveConflicts: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) == 0 {
		t.Fatal("no findings; the input no longer exercises the back-fill")
	}
	for _, r := range res {
		if !strings.ContainsFunc(text[r.Start:r.End], func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
			t.Errorf("finding %+v covers only %q", r, text[r.Start:r.End])
		}
	}
}
