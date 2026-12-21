package core

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/content"
	"github.com/anonde-io/anonde/internal/metrics"
)

// forbiddenVault / forbiddenStore count every call. Analyze is contracted
// to never reach either, so any non-zero count is a test failure.
type forbiddenVault struct{ calls atomic.Int64 }

func (v *forbiddenVault) Put(context.Context, string, VaultEntry) error {
	v.calls.Add(1)
	return errors.New("vault.Put called")
}

func (v *forbiddenVault) Get(context.Context, string, string) (VaultEntry, error) {
	v.calls.Add(1)
	return VaultEntry{}, errors.New("vault.Get called")
}

func (v *forbiddenVault) Delete(context.Context, string, string) error {
	v.calls.Add(1)
	return errors.New("vault.Delete called")
}

func (v *forbiddenVault) Stats() VaultStats { return VaultStats{} }

type forbiddenStore struct{ calls atomic.Int64 }

func (s *forbiddenStore) Put(context.Context, StoreRecord) error {
	s.calls.Add(1)
	return errors.New("store.Put called")
}

func (s *forbiddenStore) Get(context.Context, string, string) (StoreRecord, error) {
	s.calls.Add(1)
	return StoreRecord{}, errors.New("store.Get called")
}

func (s *forbiddenStore) Delete(context.Context, string, string) (bool, error) {
	s.calls.Add(1)
	return false, errors.New("store.Delete called")
}

func (s *forbiddenStore) Stats() StoreStats { return StoreStats{} }

func newListsTestService() *Service {
	return NewService(
		anonde.DefaultAnalyzerEngine(),
		anonde.DefaultAnonymizerEngine(),
		newTestVault(),
		newTestStore(),
		allowAllPolicy{},
		metrics.NewNoop(),
	)
}

// TestAnalyze_NeverTouchesVaultOrStore pins the detection-only contract:
// for every accepted content_format, with a deny_list that forces a
// finding, Analyze returns findings without a single vault or store call
// and without advancing any tenant's token counter.
func TestAnalyze_NeverTouchesVaultOrStore(t *testing.T) {
	vault := &forbiddenVault{}
	store := &forbiddenStore{}
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(), vault, store, allowAllPolicy{}, metrics.NewNoop())

	cases := map[string]string{
		"text":   "Mail alice@example.com about STARFLEET",
		"json":   `{"note":"Mail alice@example.com about STARFLEET"}`,
		"ndjson": `{"a":"alice@example.com"}` + "\n" + `{"b":"STARFLEET"}` + "\n",
		"logs":   "INFO mail alice@example.com\n" + `{"msg":"STARFLEET"}` + "\n",
		"auto":   `{"note":"Mail alice@example.com about STARFLEET"}`,
	}
	for format, doc := range cases {
		resp, err := svc.Analyze(context.Background(), AnalyzeRequest{
			Content:       doc,
			ContentFormat: format,
			Language:      "en",
			DenyList:      []string{"starfleet"},
		})
		if err != nil {
			t.Fatalf("%s: Analyze: %v", format, err)
		}
		var sawEmail, sawDeny bool
		for _, f := range resp.Findings {
			got := doc[f.Start:f.End]
			switch f.EntityType {
			case "EMAIL_ADDRESS":
				sawEmail = got == "alice@example.com"
			case "DENY_LIST":
				sawDeny = got == "STARFLEET"
			}
		}
		if !sawEmail || !sawDeny {
			t.Fatalf("%s: want EMAIL_ADDRESS and DENY_LIST findings slicing back to the source, got %+v", format, resp.Findings)
		}
	}
	if n := vault.calls.Load(); n != 0 {
		t.Fatalf("Analyze made %d vault calls, want 0", n)
	}
	if n := store.calls.Load(); n != 0 {
		t.Fatalf("Analyze made %d store calls, want 0", n)
	}
	svc.tokenSeqMu.Lock()
	minted := len(svc.tokenSeqByTenant)
	svc.tokenSeqMu.Unlock()
	if minted != 0 {
		t.Fatalf("Analyze advanced the token counter for %d tenants, want 0", minted)
	}
}

// TestAnalyze_MatchesIngestFindings: /v1/analyses must report exactly the
// spans /v1/anonymizations tokenizes for the same input and options.
func TestAnalyze_MatchesIngestFindings(t *testing.T) {
	docs := map[string]string{
		"text":   "Elena Rossi, alice@example.com, IBAN DE89 3704 0044 0532 0130 00, Projekt STARFLEET",
		"json":   twoLeafJSON,
		"ndjson": twoLineNDJSON,
		"logs":   "user alice@example.com logged in\n" + `{"email":"bob@example.com"}` + "\n",
	}
	for format, doc := range docs {
		svc := newListsTestService()
		ing, err := svc.Ingest(context.Background(), IngestRequest{
			TenantID: "acme", Content: doc, ContentFormat: format, Language: "en",
			DenyList: []string{"starfleet"},
		})
		if err != nil {
			t.Fatalf("%s: Ingest: %v", format, err)
		}
		an, err := svc.Analyze(context.Background(), AnalyzeRequest{
			Content: doc, ContentFormat: format, Language: "en",
			DenyList: []string{"starfleet"},
		})
		if err != nil {
			t.Fatalf("%s: Analyze: %v", format, err)
		}
		if len(an.Findings) == 0 {
			t.Fatalf("%s: no findings", format)
		}
		if !reflect.DeepEqual(an.Findings, ing.Findings) {
			t.Fatalf("%s: Analyze findings differ from Ingest\nanalyze: %+v\ningest:  %+v", format, an.Findings, ing.Findings)
		}
		if an.ContentFormat != format || an.Language != "en" {
			t.Fatalf("%s: resolved format/language = %q/%q", format, an.ContentFormat, an.Language)
		}
	}
}

func TestAnalyze_ResolvesAutoFormatAndLanguage(t *testing.T) {
	svc := newListsTestService()
	resp, err := svc.Analyze(context.Background(), AnalyzeRequest{
		Content:       `{"a":"x"}` + "\n" + `{"b":"alice@example.com"}` + "\n",
		ContentFormat: "auto",
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if resp.ContentFormat != content.FormatNDJSON {
		t.Fatalf("content_format = %q, want ndjson", resp.ContentFormat)
	}
	if resp.Language == "" {
		t.Fatal("resolved language is empty; want detected or default")
	}
}

func TestAnalyze_RejectsInvalidRequests(t *testing.T) {
	svc := newListsTestService()
	cases := []struct {
		name string
		req  AnalyzeRequest
		want string
	}{
		{"empty content", AnalyzeRequest{}, "content is required"},
		{"pdf", AnalyzeRequest{Content: "JVBERi0=", ContentFormat: "pdf"}, "not supported for analysis"},
		{"unknown format", AnalyzeRequest{Content: "x", ContentFormat: "xml"}, "unsupported content_format"},
		{"bad json", AnalyzeRequest{Content: "{not json", ContentFormat: "json"}, ""},
	}
	for _, tc := range cases {
		_, err := svc.Analyze(context.Background(), tc.req)
		if err == nil {
			t.Fatalf("%s: expected an error", tc.name)
		}
		if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error %q does not mention %q", tc.name, err, tc.want)
		}
	}

	noAnalyzer := NewService(nil, nil, newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	if _, err := noAnalyzer.Analyze(context.Background(), AnalyzeRequest{Content: "x"}); err == nil {
		t.Fatal("Analyze without an analyzer must fail, not panic or succeed")
	}
}

// TestIngest_AllowListKeepsTermDenyListTokenizesTerm covers both lists on
// the vault-backed path, including that a deny_list hit round-trips.
func TestIngest_AllowListKeepsTermDenyListTokenizesTerm(t *testing.T) {
	svc := newListsTestService()
	ctx := context.Background()
	const doc = "Write to fixture@example.com and bob@example.com about Projekt STARFLEET."
	resp, err := svc.Ingest(ctx, IngestRequest{
		TenantID: "acme", ID: "lists", Content: doc, Language: "en",
		AllowList: []string{"  FIXTURE@example.com "},
		DenyList:  []string{"starfleet"},
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	out := resp.AnonymizedContent
	if !strings.Contains(out, "fixture@example.com") {
		t.Fatalf("allow-listed email was anonymized: %q", out)
	}
	if strings.Contains(out, "bob@example.com") {
		t.Fatalf("non-allow-listed email leaked: %q", out)
	}
	if strings.Contains(strings.ToLower(out), "starfleet") {
		t.Fatalf("deny-listed term leaked: %q", out)
	}
	if !strings.Contains(out, "<DENY_LIST_") {
		t.Fatalf("expected a DENY_LIST token, got %q", out)
	}

	rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "acme", ID: "lists", Actor: "t", Purpose: "t", Content: out})
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if rev.DeanonymizedContent != doc {
		t.Fatalf("reveal = %q, want %q", rev.DeanonymizedContent, doc)
	}
}

func TestSynthesize_AllowAndDenyLists(t *testing.T) {
	svc := newListsTestService()
	resp, err := svc.Synthesize(context.Background(), SynthesizeRequest{
		Content:   "Write to fixture@example.com and bob@example.com about Projekt STARFLEET.",
		Language:  "en",
		AllowList: []string{"fixture@example.com"},
		DenyList:  []string{"STARFLEET"},
	})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if !strings.Contains(resp.Content, "fixture@example.com") {
		t.Fatalf("allow-listed email was synthesized: %q", resp.Content)
	}
	if strings.Contains(resp.Content, "bob@example.com") || strings.Contains(resp.Content, "STARFLEET") {
		t.Fatalf("expected bob@ and STARFLEET replaced, got %q", resp.Content)
	}
}

// TestTermListLimits checks the documented caps on every entry point:
// exactly at the limit is accepted, one over is rejected before analysis.
func TestTermListLimits(t *testing.T) {
	atLimit := make([]string, MaxListEntries)
	for i := range atLimit {
		atLimit[i] = strings.Repeat("a", MaxListTermBytes-4) + string(rune('A'+i%26)) + "zzz"
	}
	tooMany := append(append([]string(nil), atLimit...), "one-more")
	tooLong := []string{strings.Repeat("x", MaxListTermBytes+1)}

	svc := newListsTestService()
	ctx := context.Background()
	calls := map[string]func(allow, deny []string) error{
		"ingest": func(allow, deny []string) error {
			_, err := svc.Ingest(ctx, IngestRequest{TenantID: "t", Content: "hello world", Language: "en", AllowList: allow, DenyList: deny})
			return err
		},
		"synthesize": func(allow, deny []string) error {
			_, err := svc.Synthesize(ctx, SynthesizeRequest{Content: "hello world", Language: "en", AllowList: allow, DenyList: deny})
			return err
		},
		"analyze": func(allow, deny []string) error {
			_, err := svc.Analyze(ctx, AnalyzeRequest{Content: "hello world", Language: "en", AllowList: allow, DenyList: deny})
			return err
		},
	}
	for name, call := range calls {
		if err := call(atLimit, atLimit); err != nil {
			t.Fatalf("%s: lists at the limit rejected: %v", name, err)
		}
		for _, bad := range []struct {
			label       string
			allow, deny []string
			want        string
		}{
			{"allow too many", tooMany, nil, "allow_list has 257 entries"},
			{"deny too many", nil, tooMany, "deny_list has 257 entries"},
			{"allow too long", tooLong, nil, "allow_list[0] is 257 bytes"},
			{"deny too long", nil, tooLong, "deny_list[0] is 257 bytes"},
		} {
			err := call(bad.allow, bad.deny)
			if err == nil || !strings.Contains(err.Error(), bad.want) {
				t.Fatalf("%s/%s: err = %v, want it to mention %q", name, bad.label, err, bad.want)
			}
		}
	}
}

// TestDenyList_ExactAfterCaseFoldShiftAndANSI: the analyzer's own deny
// scan reports " STARFLEE" after "ẞ" (leaking the final "T") and misses a
// term split by a nested ANSI escape. The request deny_list must cover the
// exact term on every path.
func TestDenyList_ExactAfterCaseFoldShiftAndANSI(t *testing.T) {
	ctx := context.Background()
	svc := newListsTestService()
	deny := []string{"starfleet"}
	tokenRE := regexp.MustCompile(`<DENY_LIST_[^>]+>`)

	const doc = "STRAẞE: Projekt STARFLEET startet"
	ing, err := svc.Ingest(ctx, IngestRequest{TenantID: "t", ID: "sharp", Content: doc, Language: "de", DenyList: deny})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if got := tokenRE.ReplaceAllString(ing.AnonymizedContent, "<X>"); got != "STRAẞE: Projekt <X> startet" {
		t.Fatalf("Ingest anonymized = %q", ing.AnonymizedContent)
	}
	rev, err := svc.Reveal(ctx, RevealRequest{TenantID: "t", ID: "sharp", Actor: "a", Purpose: "p", Content: ing.AnonymizedContent})
	if err != nil || rev.DeanonymizedContent != doc {
		t.Fatalf("Reveal = %q, %v", rev.DeanonymizedContent, err)
	}
	syn, err := svc.Synthesize(ctx, SynthesizeRequest{Content: doc, Language: "de", DenyList: deny})
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if !strings.HasPrefix(syn.Content, "STRAẞE: Projekt ") || !strings.HasSuffix(syn.Content, " startet") || strings.Contains(syn.Content, "STARFLEET") {
		t.Fatalf("Synthesize = %q", syn.Content)
	}
	an, err := svc.Analyze(ctx, AnalyzeRequest{Content: doc, Language: "de", DenyList: deny})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if !hasSpan(doc, an.Findings, "DENY_LIST", "STARFLEET") {
		t.Fatalf("Analyze findings = %+v", an.Findings)
	}

	const nested = "STRAẞE STAR\x1b[\x1b[1m1mFLEET end"
	ing, err = svc.Ingest(ctx, IngestRequest{TenantID: "t", Content: nested, Language: "de", DenyList: deny})
	if err != nil {
		t.Fatalf("Ingest(nested ansi): %v", err)
	}
	if out := ing.AnonymizedContent; strings.Contains(out, "STAR") || strings.Contains(out, "FLEET") || !strings.HasSuffix(out, " end") {
		t.Fatalf("Ingest(nested ansi) anonymized = %q", out)
	}
	an, err = svc.Analyze(ctx, AnalyzeRequest{Content: nested, Language: "de", DenyList: deny})
	if err != nil {
		t.Fatalf("Analyze(nested ansi): %v", err)
	}
	if !hasSpan(nested, an.Findings, "DENY_LIST", "STAR\x1b[\x1b[1m1mFLEET") {
		t.Fatalf("Analyze(nested ansi) findings = %+v", an.Findings)
	}
}

func hasSpan(doc string, fs []analyzer.RecognizerResult, typ, surface string) bool {
	for _, f := range fs {
		if f.EntityType == typ && f.Start >= 0 && f.End <= len(doc) && doc[f.Start:f.End] == surface {
			return true
		}
	}
	return false
}

func coveredBytes(fs []analyzer.RecognizerResult) map[int]bool {
	out := map[int]bool{}
	for _, f := range fs {
		for i := f.Start; i < f.End; i++ {
			out[i] = true
		}
	}
	return out
}

// TestDenyList_NeverShrinksCoverage is the regression for deny terms
// evicting wider findings: the analyzer's RemoveConflicts drops a
// lower-scored PERSON / URL / address span whole when a score-1.0 deny hit
// sits inside it. Adding any deny term must only ever ADD coverage.
func TestDenyList_NeverShrinksCoverage(t *testing.T) {
	ctx := context.Background()
	svc := newListsTestService()
	const doc = "Herr Thomas Becker, Hauptstraße 12, 10115 Berlin, https://intranet.example.org/u/tbecker"
	base, err := svc.Analyze(ctx, AnalyzeRequest{Content: doc, Language: "de"})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(base.Findings) < 3 {
		t.Fatalf("baseline found too little to test eviction: %+v", base.Findings)
	}
	baseCov := coveredBytes(base.Findings)
	for _, term := range []string{"Becker", "Berlin", "example.org", "Hauptstraße", "Thomas Becker, Haupt", "12, 10115"} {
		an, err := svc.Analyze(ctx, AnalyzeRequest{Content: doc, Language: "de", DenyList: []string{term}})
		if err != nil {
			t.Fatalf("%q: Analyze: %v", term, err)
		}
		cov := coveredBytes(an.Findings)
		for i := range baseCov {
			if !cov[i] {
				t.Fatalf("deny %q lost coverage of byte %d (%q); findings %+v", term, i, doc[i:], an.Findings)
			}
		}
		at := strings.Index(doc, term)
		for i := at; i < at+len(term); i++ {
			if !cov[i] {
				t.Fatalf("deny %q does not cover its own term at byte %d", term, i)
			}
		}
		ing, err := svc.Ingest(ctx, IngestRequest{TenantID: "t", Content: doc, Language: "de", DenyList: []string{term}})
		if err != nil {
			t.Fatalf("%q: Ingest: %v", term, err)
		}
		for _, f := range base.Findings {
			if surface := doc[f.Start:f.End]; strings.Contains(ing.AnonymizedContent, surface) {
				t.Fatalf("deny %q: %s %q leaked: %q", term, f.EntityType, surface, ing.AnonymizedContent)
			}
		}
	}
}

// TestIngest_DenyHitCapRollsBack: a request whose deny_list matches more
// than content.MaxDenyListHits times fails, and the tokens its earlier JSON
// leaves minted are rolled back.
func TestIngest_DenyHitCapRollsBack(t *testing.T) {
	vault := newTestVault()
	svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(), vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	doc := `{"a":"alice@example.com","b":"` + strings.Repeat("a", content.MaxDenyListHits+1) + `"}`
	_, err := svc.Ingest(context.Background(), IngestRequest{TenantID: "t", ContentFormat: "json", Language: "en", Content: doc, DenyList: []string{"a"}})
	if !errors.Is(err, content.ErrDenyListTooManyHits) {
		t.Fatalf("err = %v, want ErrDenyListTooManyHits", err)
	}
	if left := vaultKeySet(vault); len(left) != 0 {
		t.Fatalf("failed ingest left %d vault entries behind: %v", len(left), left)
	}
	if _, err := svc.Analyze(context.Background(), AnalyzeRequest{Content: strings.Repeat("a ", content.MaxDenyListHits+1), DenyList: []string{"a", "A"}}); !errors.Is(err, content.ErrDenyListTooManyHits) {
		t.Fatalf("Analyze err = %v, want ErrDenyListTooManyHits", err)
	}
}

// TestAnalyze_ExactOffsets: every span Analyze returns slices the
// SUBMITTED content exactly, through JSON escapes, surrogate pairs, ANSI
// sequences, multibyte text and per-line splitting. A span covering an
// escape covers the whole escape.
func TestAnalyze_ExactOffsets(t *testing.T) {
	svc := newListsTestService()
	cases := []struct {
		format, doc string
		want        []string
	}{
		{"json", `{"msg":"caf\u00e9 \"x\" contact alice@example.com now"}`, []string{"alice@example.com"}},
		{"json", `{"m":"alice\u0040example.com"}`, []string{`alice\u0040example.com`}},
		{"json", `{"m":"\ud83d\ude00 \ud800 alice@example.com","n":["\t bob@example.com"]}`, []string{"alice@example.com", "bob@example.com"}},
		{"text", "\x1b[31mERROR\x1b[0m contact alice@example.com now", []string{"alice@example.com"}},
		{"text", "Müller 漢字 😀 alice@example.com", []string{"alice@example.com"}},
		{"text", "mail ali\x1b[1mce@example.com", []string{"ali\x1b[1mce@example.com"}},
		{"logs", "\x1b[32mINFO\x1b[0m mail alice@example.com\n" + `{"m":"\u00e9 bob@example.com"}` + "\n", []string{"alice@example.com", "bob@example.com"}},
		{"ndjson", `{"a":"\u00e9\u00e9 x"}` + "\n" + `{"b":"\"q\" bob@example.com"}` + "\n", []string{"bob@example.com"}},
	}
	for _, tc := range cases {
		resp, err := svc.Analyze(context.Background(), AnalyzeRequest{Content: tc.doc, ContentFormat: tc.format, Language: "en"})
		if err != nil {
			t.Fatalf("%s %q: %v", tc.format, tc.doc, err)
		}
		var got []string
		for _, f := range resp.Findings {
			if f.Start < 0 || f.End > len(tc.doc) || f.Start >= f.End {
				t.Fatalf("%s %q: span [%d,%d) out of bounds", tc.format, tc.doc, f.Start, f.End)
			}
			if f.EntityType == "EMAIL_ADDRESS" {
				got = append(got, tc.doc[f.Start:f.End])
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s %q: email spans = %q, want %q", tc.format, tc.doc, got, tc.want)
		}
	}
}

// TestMergeAnalysisCfg_ListsExtendDefaults: request lists add to the
// boot-time lists, and never write into the shared defaults' backing
// array (a data race and a cross-request leak of list entries).
func TestMergeAnalysisCfg_ListsExtendDefaults(t *testing.T) {
	baseAllow := make([]string, 1, 8)
	baseAllow[0] = "server-allow"
	baseDeny := make([]string, 1, 8)
	baseDeny[0] = "server-deny"
	base := analyzer.AnalysisConfig{AllowList: baseAllow, DenyList: baseDeny}

	got := mergeAnalysisCfg(base, RedactOptions{AllowList: []string{"req-allow"}, DenyList: []string{"req-deny"}})
	if !reflect.DeepEqual(got.AllowList, []string{"server-allow", "req-allow"}) {
		t.Fatalf("AllowList = %v", got.AllowList)
	}
	if !reflect.DeepEqual(got.DenyList, []string{"server-deny", "req-deny"}) {
		t.Fatalf("DenyList = %v", got.DenyList)
	}
	if spare := baseAllow[:2]; spare[1] != "" {
		t.Fatalf("merge wrote %q into the defaults' allow backing array", spare[1])
	}
	if spare := baseDeny[:2]; spare[1] != "" {
		t.Fatalf("merge wrote %q into the defaults' deny backing array", spare[1])
	}

	same := mergeAnalysisCfg(base, RedactOptions{})
	if !reflect.DeepEqual(same.AllowList, baseAllow) || !reflect.DeepEqual(same.DenyList, baseDeny) {
		t.Fatalf("no request lists should keep the defaults, got %v / %v", same.AllowList, same.DenyList)
	}
}

// TestPDFTextMode_AllowAndDenyLists drives the real text-mode redactor on
// a generated PDF: the allow-listed e-mail is not counted, the deny-listed
// term is.
func TestPDFTextMode_AllowAndDenyLists(t *testing.T) {
	pdf, err := content.RenderTextAsPDF("Projekt STARFLEET. Mail fixture@example.com or bob@example.com.")
	if err != nil {
		t.Fatalf("render pdf: %v", err)
	}
	red := NewPDFRedactor(content.RedactPDFOptions{
		Engine:      anonde.DefaultAnalyzerEngine(),
		AnalysisCfg: analyzer.AnalysisConfig{ScoreThreshold: 0.3, Language: "en"},
	})
	_, stats, err := red.Redact(context.Background(), pdf, RedactOptions{
		Mode:       "text",
		DisableNER: true,
		AllowList:  []string{"fixture@example.com"},
		DenyList:   []string{"starfleet"},
	})
	if err != nil {
		t.Fatalf("Redact: %v", err)
	}
	if stats.ByType["DENY_LIST"] != 1 {
		t.Fatalf("DENY_LIST count = %d, want 1 (stats %+v)", stats.ByType["DENY_LIST"], stats.ByType)
	}
	if stats.ByType["EMAIL_ADDRESS"] != 1 {
		t.Fatalf("EMAIL_ADDRESS count = %d, want 1: only bob@, fixture@ is allow-listed (stats %+v)", stats.ByType["EMAIL_ADDRESS"], stats.ByType)
	}

	// A deny term inside a wider finding must not evict it in text mode
	// either: "example" sits inside both e-mails, which stay EMAIL_ADDRESS.
	_, stats, err = red.Redact(context.Background(), pdf, RedactOptions{
		Mode:       "text",
		DisableNER: true,
		DenyList:   []string{"example"},
	})
	if err != nil {
		t.Fatalf("Redact: %v", err)
	}
	if stats.ByType["EMAIL_ADDRESS"] != 2 || stats.ByType["DENY_LIST"] != 0 {
		t.Fatalf("deny term inside e-mails: stats %+v, want 2 EMAIL_ADDRESS and no DENY_LIST", stats.ByType)
	}
}

// TestRedactPDF_RejectsOversizeListsBeforeRedacting: the limit check runs
// in the service, ahead of the (expensive) redactor.
func TestRedactPDF_RejectsOversizeListsBeforeRedacting(t *testing.T) {
	svc := newListsTestService()
	called := false
	svc.SetPDFRedactor(redactorFunc(func() { called = true }))
	_, _, _, err := svc.RedactPDF(context.Background(), "acme", []byte("%PDF-1.4"), RedactOptions{
		DenyList: make([]string, MaxListEntries+1),
	})
	if err == nil || !strings.Contains(err.Error(), "deny_list has 257 entries") {
		t.Fatalf("err = %v, want deny_list limit error", err)
	}
	if called {
		t.Fatal("redactor ran despite the oversize list")
	}
}

type redactorFunc func()

func (f redactorFunc) Redact(context.Context, []byte, RedactOptions) ([]byte, RedactStats, error) {
	f()
	return []byte("%PDF"), RedactStats{}, nil
}

// fakeRecognizer is a registry entry with fixed metadata for ListEntities.
type fakeRecognizer struct {
	name      string
	entities  []string
	languages []string
}

func (f fakeRecognizer) Name() string                 { return f.name }
func (f fakeRecognizer) SupportedEntities() []string  { return f.entities }
func (f fakeRecognizer) SupportedLanguages() []string { return f.languages }
func (f fakeRecognizer) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}

func TestListEntities_ReadsLiveRegistry(t *testing.T) {
	reg := analyzer.NewRecognizerRegistry()
	reg.Add(
		fakeRecognizer{"ZRecognizer", []string{"PHONE_NUMBER"}, []string{"de"}},
		fakeRecognizer{"ARecognizer", []string{"PHONE_NUMBER", "EMAIL_ADDRESS"}, []string{"*"}},
		fakeRecognizer{"ZRecognizer", []string{"ID"}, []string{"en"}}, // same name, folded
		fakeRecognizer{"Empty", nil, []string{"en"}},
	)
	svc := NewService(analyzer.NewAnalyzerEngine(reg), nil, newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	ctx := context.Background()

	all, err := svc.ListEntities(ctx, "")
	if err != nil {
		t.Fatalf("ListEntities: %v", err)
	}
	wantEntities := []EntityInfo{
		{EntityType: "EMAIL_ADDRESS", Recognizers: []string{"ARecognizer"}},
		{EntityType: "ID", Recognizers: []string{"ZRecognizer"}},
		{EntityType: "PHONE_NUMBER", Recognizers: []string{"ARecognizer", "ZRecognizer"}},
	}
	if !reflect.DeepEqual(all.Entities, wantEntities) {
		t.Fatalf("entities = %+v\nwant %+v", all.Entities, wantEntities)
	}
	wantRecognizers := []RecognizerInfo{
		{Name: "ARecognizer", SupportedEntities: []string{"EMAIL_ADDRESS", "PHONE_NUMBER"}, SupportedLanguages: []string{"*"}},
		{Name: "Empty", SupportedEntities: []string{}, SupportedLanguages: []string{"en"}},
		{Name: "ZRecognizer", SupportedEntities: []string{"ID", "PHONE_NUMBER"}, SupportedLanguages: []string{"de", "en"}},
	}
	if !reflect.DeepEqual(all.Recognizers, wantRecognizers) {
		t.Fatalf("recognizers = %+v\nwant %+v", all.Recognizers, wantRecognizers)
	}

	de, err := svc.ListEntities(ctx, "de")
	if err != nil {
		t.Fatalf("ListEntities(de): %v", err)
	}
	wantDE := []EntityInfo{
		{EntityType: "EMAIL_ADDRESS", Recognizers: []string{"ARecognizer"}},
		{EntityType: "PHONE_NUMBER", Recognizers: []string{"ARecognizer", "ZRecognizer"}},
	}
	if !reflect.DeepEqual(de.Entities, wantDE) {
		t.Fatalf("de entities = %+v\nwant %+v", de.Entities, wantDE)
	}

	// Runtime additions show up on the next call: nothing is cached.
	reg.Add(fakeRecognizer{"LateRecognizer", []string{"UK_NHS"}, []string{"*"}})
	again, err := svc.ListEntities(ctx, "de")
	if err != nil {
		t.Fatalf("ListEntities after Add: %v", err)
	}
	found := false
	for _, e := range again.Entities {
		if e.EntityType == "UK_NHS" {
			found = true
		}
	}
	if !found {
		t.Fatalf("recognizer added at runtime not listed: %+v", again.Entities)
	}

	noAnalyzer := NewService(nil, nil, newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	if _, err := noAnalyzer.ListEntities(ctx, ""); err == nil {
		t.Fatal("ListEntities without an analyzer must fail")
	}
}

// TestListEntities_DefaultEngineCoversEveryRegisteredType checks the real
// pattern registry end to end: every type any registered recognizer
// declares is listed, so a recognizer a later lane adds appears without
// touching this code.
func TestListEntities_DefaultEngineCoversEveryRegisteredType(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	svc := NewService(eng, nil, newTestVault(), newTestStore(), allowAllPolicy{}, metrics.NewNoop())
	cat, err := svc.ListEntities(context.Background(), "")
	if err != nil {
		t.Fatalf("ListEntities: %v", err)
	}
	listed := map[string]map[string]bool{}
	for _, e := range cat.Entities {
		listed[e.EntityType] = map[string]bool{}
		for _, r := range e.Recognizers {
			listed[e.EntityType][r] = true
		}
	}
	for _, rec := range eng.Registry.All() {
		for _, et := range rec.SupportedEntities() {
			if !listed[et][rec.Name()] {
				t.Fatalf("%s (from %s) missing from ListEntities", et, rec.Name())
			}
		}
	}
	if len(cat.Recognizers) == 0 || len(listed["EMAIL_ADDRESS"]) == 0 {
		t.Fatalf("default engine should list EMAIL_ADDRESS, got %+v", cat.Entities)
	}
}

// TestLines_CallbackErrorDoesNotFallBackToText: in logs and ndjson, an
// error raised while analyzing a JSON line's values (here the deny-list
// nesting limit) fails the request. Re-running that line as text would
// leave the email hidden by the \u0040 escape in the output and drop the
// token already minted for it.
func TestLines_CallbackErrorDoesNotFallBackToText(t *testing.T) {
	line := `{"e":"alice\u0040example.com","x":"` + strings.Repeat(`\u001b[`, 14) + "1m" + strings.Repeat("1m", 13) + `ok"}`
	for _, format := range []string{"logs", "ndjson"} {
		vault := newTestVault()
		svc := NewService(anonde.DefaultAnalyzerEngine(), anonde.DefaultAnonymizerEngine(), vault, newTestStore(), allowAllPolicy{}, metrics.NewNoop())
		doc := line + "\n"
		resp, err := svc.Ingest(context.Background(), IngestRequest{TenantID: "t", ContentFormat: format, Language: "en", Content: doc, DenyList: []string{"zzz"}})
		if !errors.Is(err, content.ErrDenyListNestedEscapes) {
			out := ""
			if resp != nil {
				out = resp.AnonymizedContent
			}
			t.Fatalf("%s Ingest err = %v (output %q), want ErrDenyListNestedEscapes", format, err, out)
		}
		if strings.Contains(err.Error(), "not valid JSON") {
			t.Fatalf("%s: a callback error was reported as a JSON parse error: %v", format, err)
		}
		if left := vaultKeySet(vault); len(left) != 0 {
			t.Fatalf("%s: failed ingest left %d vault entries behind: %v", format, len(left), left)
		}
		if _, err := svc.Synthesize(context.Background(), SynthesizeRequest{ContentFormat: format, Language: "en", Content: doc, DenyList: []string{"zzz"}}); !errors.Is(err, content.ErrDenyListNestedEscapes) {
			t.Fatalf("%s Synthesize err = %v, want ErrDenyListNestedEscapes", format, err)
		}
		if _, err := svc.Analyze(context.Background(), AnalyzeRequest{ContentFormat: format, Language: "en", Content: doc, DenyList: []string{"zzz"}}); !errors.Is(err, content.ErrDenyListNestedEscapes) {
			t.Fatalf("%s Analyze err = %v, want ErrDenyListNestedEscapes", format, err)
		}
	}

	// A logs line that only looks like JSON still falls back to text.
	svc := newListsTestService()
	resp, err := svc.Ingest(context.Background(), IngestRequest{TenantID: "t", ContentFormat: "logs", Language: "en", Content: "{not json alice@example.com\n"})
	if err != nil {
		t.Fatalf("logs fallback: %v", err)
	}
	if strings.Contains(resp.AnonymizedContent, "alice@example.com") {
		t.Fatalf("logs fallback left the email in place: %q", resp.AnonymizedContent)
	}
}

// TestAnalyze_SeesValuesShadowedByDuplicateKeys: JSON keeps the last
// value of a duplicate key, but the earlier value is still in the
// submitted bytes, so Analyze reports it with its exact span.
func TestAnalyze_SeesValuesShadowedByDuplicateKeys(t *testing.T) {
	svc := newListsTestService()
	cases := []struct {
		format, doc string
		want        []string
	}{
		{"json", `{"level":"info","user":"alice@example.com","user":"bob@example.com"}`, []string{"alice@example.com", "bob@example.com"}},
		{"json", `{"email":"alice@example.com","email":"x"}`, []string{"alice@example.com"}},
		{"json", `{"a":{"m":["alice\u0040example.com"]},"a":1}`, []string{`alice\u0040example.com`}},
		{"ndjson", `{"u":"alice@example.com","u":"bob@example.com"}` + "\n", []string{"alice@example.com", "bob@example.com"}},
		{"logs", "INFO start\n" + `{"u":"alice@example.com","u":"x"}` + "\n", []string{"alice@example.com"}},
	}
	for _, tc := range cases {
		resp, err := svc.Analyze(context.Background(), AnalyzeRequest{Content: tc.doc, ContentFormat: tc.format, Language: "en"})
		if err != nil {
			t.Fatalf("%s %q: %v", tc.format, tc.doc, err)
		}
		var got []string
		for _, f := range resp.Findings {
			if f.EntityType == "EMAIL_ADDRESS" {
				got = append(got, tc.doc[f.Start:f.End])
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s %q: email spans = %q, want %q", tc.format, tc.doc, got, tc.want)
		}
	}
}
