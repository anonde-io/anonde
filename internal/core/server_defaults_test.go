package core

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

func TestDefaultScoreThreshold(t *testing.T) {
	// docs and the anonde-scan CLI quote 0.3; a change is a
	// user-visible default change, not a refactor.
	if DefaultScoreThreshold != 0.3 {
		t.Fatalf("DefaultScoreThreshold = %v, want 0.3", DefaultScoreThreshold)
	}
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
		newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	if svc.defaultScore != DefaultScoreThreshold {
		t.Fatalf("NewService default score = %v, want DefaultScoreThreshold %v", svc.defaultScore, DefaultScoreThreshold)
	}
}

// zwspEmail is an address split by a ZERO WIDTH SPACE before the "@". With
// text normalization on it is an EMAIL_ADDRESS; with it off, no
// recognizer sees an address.
const zwspEmail = "jane.doe\u200B@example.com"

func hasEmailOver(findings []analyzer.RecognizerResult, doc string) bool {
	for _, f := range findings {
		if f.EntityType == "EMAIL_ADDRESS" && doc[f.Start:f.End] == zwspEmail {
			return true
		}
	}
	return false
}

// TestSetTextNormalization: normalization is on by default and the
// service-wide switch reaches every analysis path (Ingest, Synthesize,
// Analyze), in both states.
func TestSetTextNormalization(t *testing.T) {
	doc := "Please write to " + zwspEmail + " today."
	for _, tc := range []struct {
		name      string
		set       func(*Service)
		wantEmail bool
	}{
		{"default", func(*Service) {}, true},
		{"on", func(s *Service) { s.SetTextNormalization(true) }, true},
		{"off", func(s *Service) { s.SetTextNormalization(false) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newListsTestService()
			tc.set(svc)
			ctx := context.Background()

			ing, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en"})
			if err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			if got := hasEmailOver(ing.Findings, doc); got != tc.wantEmail {
				t.Fatalf("Ingest: EMAIL_ADDRESS over the whole address = %v, want %v; findings %+v", got, tc.wantEmail, ing.Findings)
			}
			if tc.wantEmail && strings.Contains(ing.AnonymizedContent, "example.com") {
				t.Fatalf("Ingest left the address in clear: %q", ing.AnonymizedContent)
			}

			syn, err := svc.Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en"})
			if err != nil {
				t.Fatalf("Synthesize: %v", err)
			}
			if got := hasEmailOver(syn.Findings, doc); got != tc.wantEmail {
				t.Fatalf("Synthesize: EMAIL_ADDRESS over the whole address = %v, want %v; findings %+v", got, tc.wantEmail, syn.Findings)
			}

			an, err := svc.Analyze(ctx, AnalyzeRequest{Content: doc, Language: "en"})
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			if got := hasEmailOver(an.Findings, doc); got != tc.wantEmail {
				t.Fatalf("Analyze: EMAIL_ADDRESS over the whole address = %v, want %v; findings %+v", got, tc.wantEmail, an.Findings)
			}
		})
	}
}

// testUUID is an RFC 9562 version-4 UUID (version digit 4, variant 8).
const testUUID = "c0ffee42-beef-4cab-8dad-0badcafe0bad"

func uuidFinding(findings []analyzer.RecognizerResult, doc string) bool {
	for _, f := range findings {
		if f.EntityType == "UUID" && doc[f.Start:f.End] == testUUID {
			return true
		}
	}
	return false
}

// TestIngest_UUIDIsDetectOnly pins plan decision D6: a UUID is reported
// in the findings, stays verbatim in the anonymized text and mints no
// vault token, while the other PII in the same document is tokenized as
// before and still reveals.
func TestIngest_UUIDIsDetectOnly(t *testing.T) {
	vault := newTestVault()
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
		vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	ctx := context.Background()

	docs := map[string]string{
		"text": "Request " + testUUID + " failed for alice@example.com.",
		"json": `{"request_id":"` + testUUID + `","user":"alice@example.com"}`,
	}
	for format, doc := range docs {
		t.Run(format, func(t *testing.T) {
			before := vault.Stats().Entries
			resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, ContentFormat: format, Language: "en"})
			if err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			if !uuidFinding(resp.Findings, doc) {
				t.Fatalf("no UUID finding over %q; findings %+v", testUUID, resp.Findings)
			}
			if !strings.Contains(resp.AnonymizedContent, testUUID) {
				t.Fatalf("UUID was rewritten: %q", resp.AnonymizedContent)
			}
			if strings.Contains(resp.AnonymizedContent, "alice@example.com") {
				t.Fatalf("email left in clear: %q", resp.AnonymizedContent)
			}
			for _, tok := range resp.Tokens {
				if tok.EntityType == "UUID" {
					t.Fatalf("a UUID token was minted: %+v", tok)
				}
			}
			if len(resp.Tokens) != 1 || resp.Tokens[0].EntityType != "EMAIL_ADDRESS" {
				t.Fatalf("tokens = %+v, want exactly the email", resp.Tokens)
			}
			if added := vault.Stats().Entries - before; added != 1 {
				t.Fatalf("vault grew by %d entries, want 1 (the email only)", added)
			}
			for _, e := range vault.m {
				if e.EntityType == "UUID" || strings.Contains(e.Cleartext, testUUID) {
					t.Fatalf("vault holds the UUID: %+v", e)
				}
			}

			rev, err := svc.Reveal(ctx, RevealRequest{
				TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test",
				Content: resp.AnonymizedContent, ContentFormat: format,
			})
			if err != nil {
				t.Fatalf("Reveal: %v", err)
			}
			if rev.DeanonymizedContent != doc {
				t.Fatalf("Reveal = %q, want the original %q", rev.DeanonymizedContent, doc)
			}
		})
	}

	// A document whose only finding is a UUID touches the vault not at all.
	before := vault.Stats().Entries
	doc := "trace " + testUUID
	resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en"})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if !uuidFinding(resp.Findings, doc) || len(resp.Tokens) != 0 || resp.AnonymizedContent != doc {
		t.Fatalf("UUID-only doc: findings %+v tokens %+v content %q; want the UUID reported, no token, text unchanged",
			resp.Findings, resp.Tokens, resp.AnonymizedContent)
	}
	if vault.Stats().Entries != before {
		t.Fatalf("vault grew by %d entries on a UUID-only document, want 0", vault.Stats().Entries-before)
	}
}

// TestSynthesize_UUIDIsDetectOnly: Synthesize reports the UUID and leaves
// it verbatim while still replacing the email.
func TestSynthesize_UUIDIsDetectOnly(t *testing.T) {
	svc := newListsTestService()
	doc := "Request " + testUUID + " failed for alice@example.com."
	resp, err := svc.Synthesize(context.Background(), SynthesizeRequest{Content: doc, Language: "en"})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if !uuidFinding(resp.Findings, doc) {
		t.Fatalf("no UUID finding; findings %+v", resp.Findings)
	}
	if !strings.Contains(resp.Content, testUUID) {
		t.Fatalf("UUID was rewritten: %q", resp.Content)
	}
	if strings.Contains(resp.Content, "alice@example.com") {
		t.Fatalf("email left in clear: %q", resp.Content)
	}
}
