package analyzer_test

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// intextLogLine: PhoneRecognizer matches across a line break ("112\n2026");
// its only leftover is the "\n".
const intextLogLine = "user=robert email=robert.bernard@acme-corp.io ip=240.252.157.112\n2026-02-23T12:32:55Z WARN password.reset"

// TestEngine_NoFindingWithoutLetterOrDigit: a leftover stretch with no letter
// or digit is dropped, or a "\n" token would eat the line break.
func TestEngine_NoFindingWithoutLetterOrDigit(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	res, err := eng.Analyze(context.Background(), intextLogLine, analyzer.AnalysisConfig{
		Language: "en", ScoreThreshold: 0.3, RemoveConflicts: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) == 0 {
		t.Fatal("no findings; the test input no longer exercises the resolver")
	}
	nl := strings.IndexByte(intextLogLine, '\n')
	for _, r := range res {
		span := intextLogLine[r.Start:r.End]
		if !strings.ContainsFunc(span, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
			t.Errorf("finding %+v covers only %q", r, span)
		}
		if r.Start <= nl && nl < r.End {
			t.Errorf("finding %+v covers the line break: %q", r, span)
		}
	}
	// The IP and timestamp on both sides stay covered whole.
	cov := backfillCovered(intextLogLine, res)
	for _, pii := range []string{"240.252.157.112", "2026-02-23T12:32:55Z"} {
		s := strings.Index(intextLogLine, pii)
		if leak := backfillLeaks(intextLogLine, s, s+len(pii), cov); leak != "" {
			t.Errorf("%q left in clear text of %q; findings %+v", leak, pii, res)
		}
	}
}
