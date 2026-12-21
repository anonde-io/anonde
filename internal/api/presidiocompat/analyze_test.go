package presidiocompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// fakeAnalyzer returns canned byte-offset results and records what the
// handler asked for. Like the engine, it applies the config's allow list
// (trimmed, case-insensitive), then its score threshold, then conflict
// resolution, in that order (analyzer.AnalyzerEngine.Analyze).
type fakeAnalyzer struct {
	mu      sync.Mutex
	results func(text string) []analyzer.RecognizerResult
	err     error
	cfgs    []analyzer.AnalysisConfig
}

func (f *fakeAnalyzer) Analyze(_ context.Context, text string, cfg analyzer.AnalysisConfig) ([]analyzer.RecognizerResult, error) {
	f.mu.Lock()
	f.cfgs = append(f.cfgs, cfg)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if f.results == nil {
		return nil, nil
	}
	var out []analyzer.RecognizerResult
	for _, r := range f.results(text) {
		if r.Start >= 0 && r.End <= len(text) && r.Start <= r.End {
			surface := strings.ToLower(strings.TrimSpace(text[r.Start:r.End]))
			if slices.ContainsFunc(cfg.AllowList, func(a string) bool { return strings.ToLower(strings.TrimSpace(a)) == surface }) {
				continue
			}
		}
		if cfg.ScoreThreshold > 0 && r.Score < cfg.ScoreThreshold {
			continue
		}
		out = append(out, r)
	}
	if cfg.RemoveConflicts {
		out = analyzer.RemoveConflicts(out)
	}
	return out, nil
}

func (f *fakeAnalyzer) lastCfg(t *testing.T) analyzer.AnalysisConfig {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cfgs) == 0 {
		t.Fatal("engine was not called")
	}
	return f.cfgs[len(f.cfgs)-1]
}

// span returns a byte-offset result over the first occurrence of sub.
func span(t *testing.T, text, sub, entity, recognizer string, score float64) analyzer.RecognizerResult {
	t.Helper()
	i := strings.Index(text, sub)
	if i < 0 {
		t.Fatalf("%q not in %q", sub, text)
	}
	return analyzer.RecognizerResult{Start: i, End: i + len(sub), EntityType: entity, RecognizerName: recognizer, Score: score}
}

// runeSpan returns the code-point span of the first occurrence of sub.
func runeSpan(t *testing.T, text, sub string) (int, int) {
	t.Helper()
	i := strings.Index(text, sub)
	if i < 0 {
		t.Fatalf("%q not in %q", sub, text)
	}
	s := utf8.RuneCountInString(text[:i])
	return s, s + utf8.RuneCountInString(sub)
}

func analyzeOK(t *testing.T, h http.Handler, body any) []resultJSON {
	t.Helper()
	raw, _ := json.Marshal(body)
	rec := serve(t, h, http.MethodPost, "/analyze", string(raw))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out []resultJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response %s: %v", rec.Body.String(), err)
	}
	return out
}

func findResult(results []resultJSON, entity string) (resultJSON, bool) {
	for _, r := range results {
		if r.EntityType == entity {
			return r, true
		}
	}
	return resultJSON{}, false
}

// realDeps wires the default patterns-only engine, as cmd/anonde does.
func realDeps() Deps {
	e := anonde.DefaultAnalyzerEngine()
	return Deps{
		Analyzer:              e,
		Recognizers:           e.Registry.All,
		DefaultScoreThreshold: 0.3,
	}
}

// A request copied unchanged from Presidio's API docs (the "Enhanced
// Request" example in docs/api-docs/api-docs.yml) must be accepted,
// including the "trace" key Presidio itself ignores and the ad-hoc ZIP
// recognizer with its context words.
const presidioDocsEnhancedRequest = `{
  "text": "John Smith drivers license is AC432223 and the zip code is 12345",
  "language": "en",
  "return_decision_process": false,
  "correlation_id": "123e4567-e89b-12d3-a456-426614174000",
  "score_threshold": 0.6,
  "entities": ["US_DRIVER_LICENSE", "ZIP"],
  "trace": false,
  "ad_hoc_recognizers":[
    {
    "name": "Zip code Recognizer",
    "supported_language": "en",
    "patterns": [
        {
        "name": "zip code (weak)",
        "regex": "(\\b\\d{5}(?:\\-\\d{4})?\\b)",
        "score": 0.01
        }
    ],
    "context": ["zip", "code"],
    "supported_entity":"ZIP"
    }
  ]
}`

func TestAnalyze_PresidioDocsRequestWorksUnchanged(t *testing.T) {
	h := New(realDeps())
	rec := serve(t, h, http.MethodPost, "/analyze", presidioDocsEnhancedRequest)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out []resultJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, r := range out {
		if r.EntityType != "US_DRIVER_LICENSE" && r.EntityType != "ZIP" {
			t.Errorf("entity %s returned although the request named only US_DRIVER_LICENSE and ZIP", r.EntityType)
		}
		if r.Score < 0.6 {
			t.Errorf("score %v below the request's threshold 0.6", r.Score)
		}
	}
	// Presidio semantics: the ZIP pattern scores 0.01, its context lifts
	// it to max(0.01+0.35, 0.4) = 0.4, still below 0.6.
	if _, ok := findResult(out, "ZIP"); ok {
		t.Errorf("ZIP at score >= 0.6, want it filtered (0.4 after context)")
	}

	// Same request at threshold 0.3: the context-boosted ZIP appears.
	var req map[string]any
	_ = json.Unmarshal([]byte(presidioDocsEnhancedRequest), &req)
	req["score_threshold"] = 0.3
	req["return_decision_process"] = true
	out = analyzeOK(t, h, req)
	zip, ok := findResult(out, "ZIP")
	if !ok {
		t.Fatalf("no ZIP result at threshold 0.3: %+v", out)
	}
	if zip.Start != 59 || zip.End != 64 || zip.Score != 0.4 {
		t.Errorf("ZIP = [%d,%d) score %v, want [59,64) score 0.4", zip.Start, zip.End, zip.Score)
	}
	ex := zip.AnalysisExplanation
	if ex == nil || ex.Recognizer != "Zip code Recognizer" || ex.SupportiveContextWord == "" ||
		ex.OriginalScore != 0.01 || ex.PatternName == nil || *ex.PatternName != "zip code (weak)" {
		t.Errorf("ZIP explanation = %+v", ex)
	}
	if zip.RecognitionMetadata["recognizer_name"] != "Zip code Recognizer" {
		t.Errorf("ZIP recognition_metadata = %v", zip.RecognitionMetadata)
	}
}

// Offsets on the wire are code points. Use the real engine on text with
// 2-, 3- and 4-byte characters before the findings.
func TestAnalyze_MultibyteOffsetsAreCodePoints(t *testing.T) {
	h := New(realDeps())
	text := "Herr Müller (王小明) 👍🏽 schrieb an jane@example.com, IBAN DE25 1002 0030 0123 4567 89."
	out := analyzeOK(t, h, map[string]any{"text": text, "language": "de"})
	runes := []rune(text)
	for _, want := range []struct{ entity, sub string }{
		{"EMAIL_ADDRESS", "jane@example.com"},
		{"IBAN_CODE", "DE25 1002 0030 0123 4567 89"},
	} {
		r, ok := findResult(out, want.entity)
		if !ok {
			t.Fatalf("no %s in %+v", want.entity, out)
		}
		s, e := runeSpan(t, text, want.sub)
		if r.Start != s || r.End != e {
			t.Errorf("%s = [%d,%d), want code points [%d,%d)", want.entity, r.Start, r.End, s, e)
		}
		if got := string(runes[r.Start:r.End]); got != want.sub {
			t.Errorf("%s covers %q, want %q", want.entity, got, want.sub)
		}
	}
	for _, r := range out {
		if r.RecognitionMetadata["recognizer_name"] == "" {
			t.Errorf("result %+v has no recognition_metadata.recognizer_name", r)
		}
		if r.AnalysisExplanation != nil {
			t.Errorf("analysis_explanation set without return_decision_process: %+v", r)
		}
	}
}

// A byte span that starts or ends inside a multi-byte character widens to
// cover the whole character, never narrows.
func TestAnalyze_ByteSpanInsideCharacterWidens(t *testing.T) {
	text := "Grüße an 王小明"
	ue := strings.Index(text, "ü")
	wang := strings.Index(text, "王")
	f := &fakeAnalyzer{results: func(string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			{Start: ue + 1, End: ue + 2, EntityType: "A", RecognizerName: "R", Score: 0.9},          // inside ü
			{Start: wang + 1, End: len(text) - 1, EntityType: "B", RecognizerName: "R", Score: 0.9}, // inside 王 .. inside 明
		}
	}}
	out := analyzeOK(t, New(Deps{Analyzer: f}), map[string]any{"text": text, "language": "de"})
	a, _ := findResult(out, "A")
	b, _ := findResult(out, "B")
	runes := []rune(text)
	if got := string(runes[a.Start:a.End]); got != "ü" {
		t.Errorf("A covers %q, want %q", got, "ü")
	}
	if got := string(runes[b.Start:b.End]); got != "王小明" {
		t.Errorf("B covers %q, want %q", got, "王小明")
	}
}

// Ad-hoc deny lists match case-insensitively on the original text, so
// offsets after characters whose case mapping changes byte length (ẞ, İ)
// stay exact.
func TestAnalyze_AdHocDenyListOffsetsAfterCaseFoldingCharacters(t *testing.T) {
	text := "STRAẞE İstanbul: Frau MÜLLER und Herr Müller, ISTANBUL"
	out := analyzeOK(t, New(Deps{Analyzer: &fakeAnalyzer{}}), map[string]any{
		"text": text, "language": "de", "score_threshold": 0,
		"ad_hoc_recognizers": []any{map[string]any{
			"name": "Names", "supported_language": "de", "supported_entity": "NAME",
			"deny_list": []string{"müller", "istanbul", "straße"}, "deny_list_score": 0.9,
		}},
	})
	runes := []rune(text)
	var got []string
	for _, r := range out {
		if r.EntityType != "NAME" || r.Score != 0.9 {
			t.Errorf("unexpected result %+v", r)
		}
		got = append(got, string(runes[r.Start:r.End]))
	}
	want := []string{"STRAẞE", "İstanbul", "MÜLLER", "Müller", "ISTANBUL"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("deny-list matches %q, want %q", got, want)
	}
}

func TestAnalyze_AllowList(t *testing.T) {
	text := "Mail jane@example.com or JANE@EXAMPLE.COM or bob@corp.test"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		var out []analyzer.RecognizerResult
		for _, sub := range []string{"jane@example.com", "JANE@EXAMPLE.COM", "bob@corp.test"} {
			out = append(out, span(t, text, sub, "EMAIL_ADDRESS", "EmailRecognizer", 1))
		}
		return out
	}}
	h := New(Deps{Analyzer: engine})
	texts := func(out []resultJSON) string {
		var s []string
		for _, r := range out {
			s = append(s, string([]rune(text)[r.Start:r.End]))
		}
		return strings.Join(s, ",")
	}

	// exact: the engine's allow list (trimmed, case-insensitive), applied
	// before the engine resolves conflicts.
	out := analyzeOK(t, h, map[string]any{"text": text, "language": "en", "allow_list": []string{" jane@example.com"}})
	if got := texts(out); got != "bob@corp.test" {
		t.Errorf("exact allow list kept %q", got)
	}
	if cfg := engine.lastCfg(t); !slices.Equal(cfg.AllowList, []string{" jane@example.com"}) || !cfg.RemoveConflicts {
		t.Errorf("exact allow list: engine config %+v, want the terms and RemoveConflicts", cfg)
	}
	// regex: a search anywhere in the finding, IGNORECASE by default.
	out = analyzeOK(t, h, map[string]any{"text": text, "language": "en", "allow_list": []string{`example\.com`}, "allow_list_match": "regex"})
	if got := texts(out); got != "bob@corp.test" {
		t.Errorf("regex allow list kept %q", got)
	}
	if cfg := engine.lastCfg(t); len(cfg.AllowList) != 0 || cfg.RemoveConflicts {
		t.Errorf("regex allow list: engine config %+v, want no engine allow list and unresolved findings", cfg)
	}
	// regex with regex_flags 0: case-sensitive.
	out = analyzeOK(t, h, map[string]any{"text": text, "language": "en", "allow_list": []string{`example\.com`}, "allow_list_match": "regex", "regex_flags": 0})
	if got := texts(out); got != "JANE@EXAMPLE.COM,bob@corp.test" {
		t.Errorf("case-sensitive regex allow list kept %q", got)
	}
	// Python-only syntax is refused, not silently ignored.
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":"x","language":"en","allow_list":["(?<=@)example"],"allow_list_match":"regex"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("lookbehind allow list: status %d, want 400", rec.Code)
	}
}

// Leak safety: an allowed finding must not take an overlapping finding it
// would have displaced in conflict resolution down with it.
func TestAnalyze_AllowListRunsBeforeConflictResolution(t *testing.T) {
	text := "Acme 0301234567 ltd"
	engine := &fakeAnalyzer{results: func(string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			{Start: 0, End: 9, EntityType: "ORGANIZATION", RecognizerName: "ENOrganizationRecognizer", Score: 0.95},
			{Start: 5, End: 15, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer", Score: 0.5},
		}
	}}
	for _, req := range []map[string]any{
		{"text": text, "language": "en", "allow_list": []string{"Acme 0301"}},
		{"text": text, "language": "en", "allow_list": []string{`^acme \d+$`}, "allow_list_match": "regex"},
	} {
		out := analyzeOK(t, New(Deps{Analyzer: engine}), req)
		if r, ok := findResult(out, "PHONE_NUMBER"); !ok || r.Start != 5 || r.End != 15 || len(out) != 1 {
			t.Fatalf("%v: phone number lost after allowing the overlapping ORG: %+v", req["allow_list_match"], out)
		}
	}
}

// Leak safety: the score threshold runs before conflict resolution, so a
// below-threshold NER finding cannot evict an above-threshold pattern
// finding and then be dropped itself.
func TestAnalyze_ThresholdRunsBeforeConflictResolution(t *testing.T) {
	text := "Patient Erika Musterfrau kam"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			span(t, text, "Erika Musterfrau", "PERSON", "DEAnomalyRecognizer", 0.85),
			span(t, text, "Erika", "PERSON", "GLiNERRecognizer", 0.2),
		}
	}}
	out := analyzeOK(t, New(Deps{Analyzer: engine, DefaultScoreThreshold: 0.3}), map[string]any{"text": text, "language": "de"})
	r, ok := findResult(out, "PERSON")
	if !ok || string([]rune(text)[r.Start:r.End]) != "Erika Musterfrau" {
		t.Fatalf("want the full pattern PERSON span, got %+v", out)
	}
}

// An ad-hoc recognizer's caller-chosen name never reaches the conflict
// resolver, so naming it after the NER recognizer claims no preference.
func TestAnalyze_AdHocNameCannotClaimNERPreference(t *testing.T) {
	text := "Herr Erika Musterfrau"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{span(t, text, "Erika Musterfrau", "PERSON", "DEAnomalyRecognizer", 0.85)}
	}}
	out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
		"text": text, "language": "de",
		"ad_hoc_recognizers": []any{map[string]any{
			"name": "GLiNERRecognizer", "supported_language": "de", "supported_entity": "PERSON",
			"deny_list": []string{"Erika"}, "deny_list_score": 0.5,
		}},
	})
	if len(out) != 1 || string([]rune(text)[out[0].Start:out[0].End]) != "Erika Musterfrau" ||
		out[0].RecognitionMetadata["recognizer_name"] != "DEAnomalyRecognizer" {
		t.Fatalf("ad-hoc result displaced the wider pattern span: %+v", out)
	}
}

func TestAnalyze_EntitiesAliasesAndFilter(t *testing.T) {
	// 46279312581 is a synthetic Steuer-ID, generated to pass the
	// recognizer's checksum.
	text := "Steuer-ID 46279312581 in 10115 Berlin"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			span(t, text, "46279312581", "DE_STEUER_ID", "DESteuerIDRecognizer", 1),
			span(t, text, "10115", "POSTAL_CODE", "DEPostalCodeRecognizer", 0.6),
			span(t, text, "Berlin", "LOCATION", "DEPlaceRecognizer", 0.7),
		}
	}}
	h := New(Deps{Analyzer: engine})
	out := analyzeOK(t, h, map[string]any{"text": text, "language": "de", "entities": []string{"DE_TAX_ID", "UK_POSTCODE"}})
	cfg := engine.lastCfg(t)
	got := map[string]bool{}
	for _, e := range cfg.Entities {
		got[e] = true
	}
	for _, want := range []string{"DE_TAX_ID", "DE_STEUER_ID", "UK_POSTCODE", "POSTAL_CODE"} {
		if !got[want] {
			t.Errorf("engine entities %v lack %s", cfg.Entities, want)
		}
	}
	// Results carry the names the request asked for.
	var types []string
	for _, r := range out {
		types = append(types, r.EntityType)
	}
	if !slices.Equal(types, []string{"DE_TAX_ID", "UK_POSTCODE"}) {
		t.Errorf("result types %v, want [DE_TAX_ID UK_POSTCODE]", types)
	}
	// One type asked for under two names is reported under both, in
	// request order; without entities, under anonde's names.
	out = analyzeOK(t, h, map[string]any{"text": text, "language": "de", "entities": []string{"de_plz", "UK_POSTCODE"}})
	types = types[:0]
	for _, r := range out {
		types = append(types, r.EntityType)
	}
	if !slices.Equal(types, []string{"DE_PLZ", "UK_POSTCODE"}) || out[0].Start != out[1].Start {
		t.Errorf("result types %v, want [DE_PLZ UK_POSTCODE] on one span", types)
	}
	out = analyzeOK(t, h, map[string]any{"text": text, "language": "de"})
	types = types[:0]
	for _, r := range out {
		types = append(types, r.EntityType)
	}
	if !slices.Equal(types, []string{"DE_STEUER_ID", "POSTAL_CODE", "LOCATION"}) {
		t.Errorf("result types without entities %v", types)
	}
}

func TestAnalyze_AdHocLanguageAndEntityGating(t *testing.T) {
	adHoc := []any{
		map[string]any{"supported_language": "de", "supported_entity": "DE_ONLY", "deny_list": []string{"alpha"}},
		map[string]any{"supported_entity": "EN_DEFAULT", "deny_list": []string{"beta"}},
		map[string]any{"supported_entity": "OTHER", "deny_list": []string{"gamma"}},
	}
	h := New(Deps{Analyzer: &fakeAnalyzer{}})
	out := analyzeOK(t, h, map[string]any{"text": "alpha beta gamma", "language": "en-US", "ad_hoc_recognizers": adHoc, "entities": []string{"EN_DEFAULT", "DE_ONLY"}})
	if len(out) != 1 || out[0].EntityType != "EN_DEFAULT" || out[0].RecognitionMetadata["recognizer_name"] != "PatternRecognizer" {
		t.Fatalf("want only EN_DEFAULT from the unnamed English recognizer, got %+v", out)
	}
}

func TestAnalyze_BatchAndDecisionProcess(t *testing.T) {
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		if i := strings.Index(text, "jane@example.com"); i >= 0 {
			return []analyzer.RecognizerResult{{Start: i, End: i + 16, EntityType: "EMAIL_ADDRESS", RecognizerName: "EmailRecognizer", Score: 1}}
		}
		return nil
	}}
	h := New(Deps{Analyzer: engine})
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":["Müller: jane@example.com","nothing", ""],"language":"de","return_decision_process":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out [][]resultJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || len(out[0]) != 1 || len(out[1]) != 0 || len(out[2]) != 0 {
		t.Fatalf("batch shape %+v", out)
	}
	r := out[0][0]
	if r.Start != 8 || r.End != 24 {
		t.Errorf("span [%d,%d), want [8,24)", r.Start, r.End)
	}
	if ex := r.AnalysisExplanation; ex == nil || ex.Recognizer != "EmailRecognizer" || ex.Score != 1 || ex.OriginalScore != 1 {
		t.Errorf("explanation %+v", ex)
	}
	// Keys appear in Presidio's alphabetical order.
	if !strings.HasPrefix(rec.Body.String(), `[[{"analysis_explanation":{`) {
		t.Errorf("body %s", rec.Body.String())
	}
}

func TestAnalyze_ScoreThreshold(t *testing.T) {
	engine := &fakeAnalyzer{results: func(string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			{Start: 0, End: 3, EntityType: "A", RecognizerName: "R", Score: 0.2},
			{Start: 4, End: 7, EntityType: "B", RecognizerName: "R", Score: 0.5},
		}
	}}
	h := New(Deps{Analyzer: engine, DefaultScoreThreshold: 0.3})
	if out := analyzeOK(t, h, map[string]any{"text": "aaa bbb", "language": "en"}); len(out) != 1 || out[0].EntityType != "B" {
		t.Errorf("default threshold 0.3: %+v", out)
	}
	if engine.lastCfg(t).ScoreThreshold != 0.3 {
		t.Errorf("engine threshold %v, want 0.3", engine.lastCfg(t).ScoreThreshold)
	}
	if out := analyzeOK(t, h, map[string]any{"text": "aaa bbb", "language": "en", "score_threshold": 0}); len(out) != 2 {
		t.Errorf("explicit threshold 0: %+v", out)
	}
	if out := analyzeOK(t, h, map[string]any{"text": "aaa bbb", "language": "en", "score_threshold": 0.6}); len(out) != 0 {
		t.Errorf("threshold 0.6: %+v", out)
	}
}

// contextRec is a recognizer with context keywords, as anonde's
// PatternRecognizer exposes them.
type contextRec struct{}

func (contextRec) Name() string                 { return "AcctRecognizer" }
func (contextRec) SupportedEntities() []string  { return []string{"ACCOUNT"} }
func (contextRec) SupportedLanguages() []string { return []string{"en"} }
func (contextRec) ContextKeywords() map[string][]string {
	return map[string][]string{"ACCOUNT": {"acct"}}
}
func (contextRec) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}

// Request context words boost anonde's own findings, Presidio-style
// (keyword substring of a context word), once: a finding whose keyword is
// already in the text window was boosted by the engine and is left alone.
// The engine applies the threshold first, so context cannot bring back a
// finding below it.
func TestAnalyze_RequestContextBoostsEngineFindingsOnce(t *testing.T) {
	// The first numbers sit more than the engine's 80-character window
	// away from "acct"; the last right after it.
	text := "ref 12345678 low 11112222 " + strings.Repeat("filler ", 15) + "acct 87654321"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			span(t, text, "12345678", "ACCOUNT", "AcctRecognizer", 0.4),
			span(t, text, "11112222", "ACCOUNT", "AcctRecognizer", 0.25),
			// The engine already boosted this one (0.4 + 0.35) from "acct".
			span(t, text, "87654321", "ACCOUNT", "AcctRecognizer", 0.75),
		}
	}}
	deps := Deps{Analyzer: engine, DefaultScoreThreshold: 0.3,
		Recognizers: func() []analyzer.EntityRecognizer { return []analyzer.EntityRecognizer{contextRec{}} }}
	h := New(deps)

	out := analyzeOK(t, h, map[string]any{"text": text, "language": "en", "return_decision_process": true})
	if len(out) != 2 || out[0].Score != 0.4 || out[1].Score != 0.75 {
		t.Fatalf("without context: %+v", out)
	}
	out = analyzeOK(t, h, map[string]any{"text": text, "language": "en", "context": []string{"Bank-Acct"}, "return_decision_process": true})
	if engine.lastCfg(t).ScoreThreshold != 0.3 {
		t.Errorf("engine threshold %v with request context, want 0.3", engine.lastCfg(t).ScoreThreshold)
	}
	if len(out) != 2 {
		t.Fatalf("with context: %+v", out)
	}
	if r := out[0]; r.Score != 0.75 || r.AnalysisExplanation.SupportiveContextWord != "acct" || r.AnalysisExplanation.OriginalScore != 0.4 {
		t.Errorf("boosted finding %+v / %+v", r, r.AnalysisExplanation)
	}
	if r := out[1]; r.Score != 0.75 || r.AnalysisExplanation.SupportiveContextWord != "" {
		t.Errorf("finding boosted twice: %+v / %+v", r, r.AnalysisExplanation)
	}
}

func TestAnalyze_RejectsBadRequests(t *testing.T) {
	h := New(Deps{Analyzer: &fakeAnalyzer{}})
	for name, body := range map[string]string{
		"no text":             `{"language":"en"}`,
		"empty text":          `{"text":"","language":"en"}`,
		"empty batch":         `{"text":[],"language":"en"}`,
		"text is a number":    `{"text":5,"language":"en"}`,
		"no language":         `{"text":"abc"}`,
		"lookbehind":          `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"(?<=a)b","score":0.5}]}]}`,
		"backreference":       `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"(a)\\1","score":0.5}]}]}`,
		"unknown ad-hoc key":  `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","deny_list":["a"],"lambda":"x"}]}`,
		"unknown pattern key": `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"a","score":0.5,"x":1}]}]}`,
		"verbose flag":        `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","deny_list":["a"],"global_regex_flags":64}]}`,
		"no entity":           `{"text":"abc","language":"en","ad_hoc_recognizers":[{"deny_list":["a"]}]}`,
		"no patterns":         `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X"}]}`,
		"score above 1":       `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"a","score":1.5}]}]}`,
		"deny score below 0":  `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","deny_list":["a"],"deny_list_score":-1}]}`,
		"bad allow mode":      `{"text":"abc","language":"en","allow_list":["a"],"allow_list_match":"fuzzy"}`,
		"bad regex_flags":     `{"text":"abc","language":"en","regex_flags":4}`,
		"ASCII and UNICODE":   `{"text":"abc","language":"en","regex_flags":160}`,
		"long context word":   `{"text":"abc","language":"en","context":["` + strings.Repeat("x", maxContextWordBytes+1) + `"]}`,
		"POSIX class":         `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"[[:alpha:]]+","score":0.5}]}]}`,
		"quoted literal":      `{"text":"abc","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"\\Qa.b\\E","score":0.5}]}]}`,
		"huge allow regex":    `{"text":"abc","language":"en","allow_list_match":"regex","allow_list":["` + strings.Repeat("a", maxRegexSourceBytes+1) + `"]}`,
		"not json":            `text=abc`,
		"trailing data":       `{"text":"abc","language":"en"} {}`,
	} {
		rec := serve(t, h, http.MethodPost, "/analyze", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
}

func TestAnalyze_EngineFailureIsAnError(t *testing.T) {
	for name, f := range map[string]*fakeAnalyzer{
		"engine error": {err: errors.New("NER recognizer failed")},
		"bad span": {results: func(string) []analyzer.RecognizerResult {
			return []analyzer.RecognizerResult{{Start: 0, End: 99, EntityType: "X", RecognizerName: "R", Score: 1}}
		}},
	} {
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		rec := serve(t, New(Deps{Analyzer: f, Logger: quiet}), http.MethodPost, "/analyze", `{"text":"abc","language":"en"}`)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want 500", name, rec.Code)
		}
	}
	notReady := New(Deps{Analyzer: &fakeAnalyzer{}, Ready: func() bool { return false }})
	if rec := serve(t, notReady, http.MethodPost, "/analyze", `{"text":"abc","language":"en"}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("not ready: status %d, want 503", rec.Code)
	}
}

func TestAnalyze_PassesServerDefaultsToEngine(t *testing.T) {
	engine := &fakeAnalyzer{}
	h := New(Deps{Analyzer: engine, DisableNER: true, DefaultScoreThreshold: 0.3})
	analyzeOK(t, h, map[string]any{"text": "abc", "language": "DE-at", "correlation_id": "c-1"})
	cfg := engine.lastCfg(t)
	if cfg.Language != "de" || !cfg.DisableNER || !cfg.RemoveConflicts || cfg.ScoreThreshold != 0.3 || len(cfg.AllowList) != 0 {
		t.Errorf("engine config %+v", cfg)
	}
}
