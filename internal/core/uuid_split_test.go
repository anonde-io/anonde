package core

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/internal/metrics"
)

// TestIngest_SplitUUIDPiecesStayDetectOnly: conflict resolution can cut a
// UUID around another finding (the other finding takes its own bytes, the
// UUID keeps the rest). The detect-only rule for UUIDs relies on findings
// never overlapping; with the pieces it must still tokenize every non-UUID
// piece, leave every UUID piece verbatim, and leave nothing else in clear.
func TestIngest_SplitUUIDPiecesStayDetectOnly(t *testing.T) {
	cases := []struct {
		name      string
		doc       string
		threshold float64
		deny      []string
		verbatim  string   // the UUID piece, left as it is
		secret    []string // must not appear in the anonymized text
		pieceType string   // type of the finding that cut the UUID
	}{
		{
			name:      "Aadhaar on the UUID's last group",
			doc:       "request 123e4567-e89b-12d3-a456-426614174000 done",
			verbatim:  "123e4567-e89b-12d3-a456-",
			secret:    []string{"426614174000"},
			pieceType: "IN_AADHAAR",
		},
		{
			name:      "name running into a UUID",
			doc:       "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20",
			threshold: 0.01, // the anomaly PERSON scores 0.25
			verbatim:  "7d1e-4b2a-9f3c-5e8d1a6b4c20",
			secret:    []string{"Kowalczyk", "cafebabe"},
			pieceType: "PERSON",
		},
		{
			name:      "deny term inside the name that runs into a UUID",
			doc:       "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20",
			threshold: 0.01,
			deny:      []string{"Kowal"},
			verbatim:  "7d1e-4b2a-9f3c-5e8d1a6b4c20",
			secret:    []string{"Kowal", "czyk", "cafebabe"},
			pieceType: "PERSON",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vault := newTestVault()
			svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
				vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
			ctx := context.Background()
			resp, err := svc.Ingest(ctx, IngestRequest{
				TenantID: "acme", Content: c.doc, Language: "en",
				ScoreThreshold: c.threshold, DenyList: c.deny,
			})
			if err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			var uuidPiece, cutter bool
			for i, f := range resp.Findings {
				if i > 0 && f.Start < resp.Findings[i-1].End {
					t.Fatalf("findings overlap: %+v", resp.Findings)
				}
				if f.EntityType == "UUID" && c.doc[f.Start:f.End] == c.verbatim {
					uuidPiece = true
				}
				if f.EntityType == c.pieceType {
					cutter = true
				}
			}
			if !uuidPiece || !cutter {
				t.Fatalf("findings %+v: want a UUID piece %q and a %s finding; the input no longer splits the UUID",
					resp.Findings, c.verbatim, c.pieceType)
			}
			out := resp.AnonymizedContent
			if !strings.Contains(out, c.verbatim) {
				t.Fatalf("UUID piece %q was rewritten: %q", c.verbatim, out)
			}
			for _, s := range c.secret {
				if strings.Contains(out, s) {
					t.Fatalf("%q left in clear text: %q", s, out)
				}
			}
			for _, tok := range resp.Tokens {
				if tok.EntityType == "UUID" {
					t.Fatalf("a UUID token was minted: %+v", tok)
				}
			}
			for _, e := range vault.m {
				if strings.Contains(e.Cleartext, c.verbatim) {
					t.Fatalf("vault holds the UUID piece: %+v", e)
				}
			}
			rev, err := svc.Reveal(ctx, RevealRequest{
				TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test", Content: out,
			})
			if err != nil {
				t.Fatalf("Reveal: %v", err)
			}
			if rev.DeanonymizedContent != c.doc {
				t.Fatalf("Reveal = %q, want %q", rev.DeanonymizedContent, c.doc)
			}
		})
	}
}
