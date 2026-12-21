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

// TestIngest_UUIDIsDetectOnly pins the detect-only UUID default: a UUID is reported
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

// TestUUIDDetectOnly_DenyListWins: a deny_list term the merge leaves
// inside a UUID finding (the whole UUID, a part of it, in any case) is
// still redacted: Ingest tokenizes the UUID as for any finding and Synthesize
// replaces it. A deny term elsewhere leaves the UUID detect-only.
func TestUUIDDetectOnly_DenyListWins(t *testing.T) {
	ctx := context.Background()
	doc := "Request " + testUUID + " failed."
	for _, term := range []string{testUUID, "0badcafe0bad", "c0ffee42", "C0FFEE42", " " + testUUID + " "} {
		t.Run("ingest "+term, func(t *testing.T) {
			vault := newTestVault()
			svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
				vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
			resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", DenyList: []string{term}})
			if err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			if strings.Contains(strings.ToLower(resp.AnonymizedContent), "0badcafe0bad") ||
				strings.Contains(strings.ToLower(resp.AnonymizedContent), "c0ffee42") {
				t.Fatalf("deny term %q left in clear: %q", term, resp.AnonymizedContent)
			}
			if len(resp.Tokens) != 1 || vault.Stats().Entries != 1 {
				t.Fatalf("tokens %+v, vault %d entries; want the UUID tokenized once", resp.Tokens, vault.Stats().Entries)
			}
			rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test", Content: resp.AnonymizedContent})
			if err != nil || rev.DeanonymizedContent != doc {
				t.Fatalf("Reveal = %q, %v; want the original", rev.DeanonymizedContent, err)
			}
		})
		t.Run("synthesize "+term, func(t *testing.T) {
			resp, err := newListsTestService().Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", DenyList: []string{term}})
			if err != nil {
				t.Fatalf("Synthesize: %v", err)
			}
			if strings.Contains(strings.ToLower(resp.Content), "0badcafe0bad") ||
				strings.Contains(strings.ToLower(resp.Content), "c0ffee42") {
				t.Fatalf("deny term %q left in clear: %q", term, resp.Content)
			}
		})
	}

	// A deny term outside the UUID does not lift detect-only for it.
	vault := newTestVault()
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
		vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", DenyList: []string{"failed"}})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if !strings.Contains(resp.AnonymizedContent, testUUID) || strings.Contains(resp.AnonymizedContent, "failed") {
		t.Fatalf("deny term outside the UUID: %q; want the UUID verbatim and %q redacted", resp.AnonymizedContent, "failed")
	}
	for _, tok := range resp.Tokens {
		if tok.EntityType == "UUID" {
			t.Fatalf("a UUID token was minted for a deny term outside it: %+v", resp.Tokens)
		}
	}

	// The override is per finding: in JSON, the leaf that holds the deny
	// term has its UUID tokenized, another leaf's UUID stays detect-only.
	jdoc := `{"a":"` + testUUID + `","b":"` + otherUUID + `"}`
	resp, err = svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: jdoc, ContentFormat: "json", Language: "en", DenyList: []string{"c0ffee42"}})
	if err != nil {
		t.Fatalf("Ingest json: %v", err)
	}
	if strings.Contains(resp.AnonymizedContent, "c0ffee42") || !strings.Contains(resp.AnonymizedContent, otherUUID) {
		t.Fatalf("json: %q; want the first UUID tokenized and the second verbatim", resp.AnonymizedContent)
	}
}

// otherUUID is a second synthetic version-4 UUID.
const otherUUID = "5eed1e55-aaaa-4bbb-9ccc-dddddddddddd"

// TestUUIDDetectOnly_DenyListPerFinding: in one text segment, the UUID
// that holds a deny term is redacted and another UUID stays detect-only,
// so a single deny term does not tokenize every UUID of a log.
func TestUUIDDetectOnly_DenyListPerFinding(t *testing.T) {
	ctx := context.Background()
	doc := "req " + testUUID + " then " + otherUUID + " and again " + otherUUID + "\n"
	vault := newTestVault()
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
		vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", DenyList: []string{"c0ffee42"}})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if strings.Contains(resp.AnonymizedContent, "c0ffee42") || strings.Count(resp.AnonymizedContent, otherUUID) != 2 {
		t.Fatalf("Ingest = %q; want the denied UUID tokenized and the other one verbatim twice", resp.AnonymizedContent)
	}
	if len(resp.Tokens) != 1 || resp.Tokens[0].EntityType != "UUID" || vault.Stats().Entries != 1 {
		t.Fatalf("tokens %+v, vault %d; want one UUID token", resp.Tokens, vault.Stats().Entries)
	}
	n := 0
	for _, f := range resp.Findings {
		if f.EntityType == "UUID" {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d UUID findings, want all 3 reported: %+v", n, resp.Findings)
	}
	rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test", Content: resp.AnonymizedContent})
	if err != nil || rev.DeanonymizedContent != doc {
		t.Fatalf("Reveal = %q, %v; want the original", rev.DeanonymizedContent, err)
	}

	syn, err := newListsTestService().Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", DenyList: []string{"c0ffee42"}})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if strings.Contains(syn.Content, "c0ffee42") || strings.Count(syn.Content, otherUUID) != 2 {
		t.Fatalf("Synthesize = %q; want the denied UUID replaced and the other one verbatim twice", syn.Content)
	}
}

// TestUUIDDetectOnly_EntitiesOverride: a request whose entities list
// names UUID (any case) gets its UUIDs anonymized like any finding; without
// UUID in the list they stay verbatim.
func TestUUIDDetectOnly_EntitiesOverride(t *testing.T) {
	ctx := context.Background()
	doc := "Request " + testUUID + " failed for alice@example.com."
	for _, entities := range [][]string{{"UUID"}, {"uuid"}, {"EMAIL_ADDRESS", "UUID"}} {
		name := strings.Join(entities, ",")
		t.Run("ingest "+name, func(t *testing.T) {
			vault := newTestVault()
			svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
				vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
			resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", Entities: entities})
			if err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			if strings.Contains(resp.AnonymizedContent, testUUID) {
				t.Fatalf("entities %v: UUID left in clear: %q", entities, resp.AnonymizedContent)
			}
			sawUUIDToken := false
			for _, tok := range resp.Tokens {
				sawUUIDToken = sawUUIDToken || tok.EntityType == "UUID"
			}
			if !sawUUIDToken {
				t.Fatalf("entities %v: no UUID token: %+v", entities, resp.Tokens)
			}
			if vault.Stats().Entries != int64(len(resp.Tokens)) {
				t.Fatalf("vault %d entries for %d tokens", vault.Stats().Entries, len(resp.Tokens))
			}
			rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test", Content: resp.AnonymizedContent})
			if err != nil || rev.DeanonymizedContent != doc {
				t.Fatalf("Reveal = %q, %v; want the original", rev.DeanonymizedContent, err)
			}
		})
		t.Run("synthesize "+name, func(t *testing.T) {
			resp, err := newListsTestService().Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", Entities: entities})
			if err != nil {
				t.Fatalf("Synthesize: %v", err)
			}
			if !uuidFinding(resp.Findings, doc) || strings.Contains(resp.Content, testUUID) {
				t.Fatalf("entities %v: findings %+v content %q; want the UUID found and replaced", entities, resp.Findings, resp.Content)
			}
		})
	}

	// No entities list, or one without UUID: the UUID stays verbatim. (With
	// a list without UUID the analyzer does not look for UUIDs at all; nil
	// is the case that exercises the detect-only default.)
	for _, entities := range [][]string{nil, {"EMAIL_ADDRESS"}} {
		vault := newTestVault()
		svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
			vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
		resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", Entities: entities})
		if err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if !strings.Contains(resp.AnonymizedContent, testUUID) || strings.Contains(resp.AnonymizedContent, "alice@example.com") {
			t.Fatalf("entities %v: %q; want the UUID verbatim and the email tokenized", entities, resp.AnonymizedContent)
		}
		for _, tok := range resp.Tokens {
			if tok.EntityType == "UUID" {
				t.Fatalf("entities %v: a UUID token was minted: %+v", entities, resp.Tokens)
			}
		}
		syn, err := newListsTestService().Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", Entities: entities})
		if err != nil {
			t.Fatalf("Synthesize: %v", err)
		}
		if !strings.Contains(syn.Content, testUUID) {
			t.Fatalf("entities %v: Synthesize replaced the UUID: %q", entities, syn.Content)
		}
	}
}

// thirdUUID is a third synthetic version-4 UUID.
const thirdUUID = "d00dfeed-1234-4abc-8def-123456789abc"

// TestUUIDDetectOnly_DenyListWhitespaceNeighbours: UUIDs separated only by
// whitespace (one per line, as in a log) are judged one by one: the
// same-type merge must not fold the kept ones into the denied one.
func TestUUIDDetectOnly_DenyListWhitespaceNeighbours(t *testing.T) {
	ctx := context.Background()
	for _, doc := range []string{
		testUUID + "\n" + otherUUID + "\n" + thirdUUID + "\n",
		otherUUID + " " + testUUID + "\t" + thirdUUID,
	} {
		vault := newTestVault()
		svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(),
			vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
		resp, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", DenyList: []string{"c0ffee42"}})
		if err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		if strings.Contains(resp.AnonymizedContent, "c0ffee42") ||
			!strings.Contains(resp.AnonymizedContent, otherUUID) || !strings.Contains(resp.AnonymizedContent, thirdUUID) {
			t.Fatalf("Ingest(%q) = %q; want only the denied UUID tokenized", doc, resp.AnonymizedContent)
		}
		if len(resp.Tokens) != 1 || vault.Stats().Entries != 1 {
			t.Fatalf("tokens %+v, vault %d; want one token for the denied UUID", resp.Tokens, vault.Stats().Entries)
		}
		if e := vault.m; len(e) == 1 {
			for _, entry := range e {
				if entry.Cleartext != testUUID {
					t.Fatalf("vault cleartext %q, want only the denied UUID", entry.Cleartext)
				}
			}
		}
		rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "acme", ID: resp.ID, Actor: "test", Purpose: "test", Content: resp.AnonymizedContent})
		if err != nil || rev.DeanonymizedContent != doc {
			t.Fatalf("Reveal = %q, %v; want the original", rev.DeanonymizedContent, err)
		}

		syn, err := newListsTestService().Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", DenyList: []string{"c0ffee42"}})
		if err != nil {
			t.Fatalf("Synthesize: %v", err)
		}
		if strings.Contains(syn.Content, "c0ffee42") || !strings.Contains(syn.Content, otherUUID) || !strings.Contains(syn.Content, thirdUUID) {
			t.Fatalf("Synthesize(%q) = %q; want only the denied UUID replaced", doc, syn.Content)
		}
	}
}

// spanRecognizer emits one UUID finding at a fixed, possibly invalid, span.
type spanRecognizer struct{ start, end int }

func (r spanRecognizer) Name() string                 { return "SpanRecognizer" }
func (r spanRecognizer) SupportedEntities() []string  { return []string{"UUID"} }
func (r spanRecognizer) SupportedLanguages() []string { return []string{"*"} }
func (r spanRecognizer) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return []analyzer.RecognizerResult{{EntityType: "UUID", Start: r.start, End: r.end, Score: 0.9, RecognizerName: r.Name()}}, nil
}

// TestUUIDDetectOnly_InvalidSpanStillRejected: a detect-only finding with
// an impossible span is not silently kept; Ingest and Synthesize reject it
// as they reject any invalid span, with or without a deny list.
func TestUUIDDetectOnly_InvalidSpanStillRejected(t *testing.T) {
	ctx := context.Background()
	doc := "sixteen bytes ok"
	for _, span := range [][2]int{{3, 1}, {0, 500}} {
		for _, deny := range [][]string{nil, {"zzz"}} {
			reg := analyzer.NewRecognizerRegistry()
			reg.Add(spanRecognizer{span[0], span[1]})
			svc := NewService(analyzer.NewAnalyzerEngine(reg), anonde.DefaultAnonymizerEngine(),
				newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
			if _, err := svc.Ingest(ctx, IngestRequest{TenantID: "acme", Content: doc, Language: "en", DenyList: deny}); err == nil {
				t.Errorf("Ingest with UUID span %v, deny %v: no error", span, deny)
			}
			if _, err := svc.Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "en", DenyList: deny}); err == nil {
				t.Errorf("Synthesize with UUID span %v, deny %v: no error", span, deny)
			}
		}
	}
}
