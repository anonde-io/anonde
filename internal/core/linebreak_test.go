package core

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/internal/metrics"
)

// TestIngest_KeepsLineBreakBetweenFindings: a phone-match leftover of only "\n" must not become a
// vault token; a leftover with digits stays a finding without its edge line break.
func TestIngest_KeepsLineBreakBetweenFindings(t *testing.T) {
	docs := map[string]struct {
		doc string
		pii []string
	}{
		"whitespace leftover": {"user=robert ip=240.252.157.112\n2026-02-23T12:32:55Z WARN password.reset\n",
			[]string{"240.252.157.112", "2026-02-23T12:32:55Z"}},
		// Only the timestamp is PII here.
		"leftover ending in a line break": {"node 128.248\n2026-02-23T12:32:55Z WARN started",
			[]string{"2026-02-23T12:32:55Z"}},
	}
	for name, tc := range docs {
		for _, format := range []string{"text", "logs"} {
			doc := tc.doc
			t.Run(name+"/"+format, func(t *testing.T) {
				svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
					newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
				resp, err := svc.Ingest(context.Background(), IngestRequest{
					TenantID: "acme", Content: doc, ContentFormat: format, Language: "en",
				})
				if err != nil {
					t.Fatalf("Ingest: %v", err)
				}
				out := resp.AnonymizedContent
				if got, want := strings.Count(out, "\n"), strings.Count(doc, "\n"); got != want {
					t.Fatalf("anonymized text has %d line breaks, want %d: %q", got, want, out)
				}
				for _, pii := range tc.pii {
					if strings.Contains(out, pii) {
						t.Fatalf("%q left in clear text: %q", pii, out)
					}
				}
				for _, f := range resp.Findings {
					if strings.TrimSpace(doc[f.Start:f.End]) == "" {
						t.Fatalf("finding %+v covers only white space", f)
					}
				}
			})
		}
	}
}
