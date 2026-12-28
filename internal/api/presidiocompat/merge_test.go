package presidiocompat

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// A loser partly overlapped by a winner keeps its uncovered part, so no text
// is left in the clear.
func TestAnalyze_PartialOverlapKeepsCoverage(t *testing.T) {
	t.Run("ad-hoc finding loses", func(t *testing.T) {
		text := "Kunde Müller: 030 1234567/K-778812"
		engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
			return []analyzer.RecognizerResult{span(t, text, "030 1234567", "PHONE_NUMBER", "PhoneRecognizer", 1)}
		}}
		out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
			"text": text, "language": "en", "return_decision_process": true,
			"ad_hoc_recognizers": []any{map[string]any{"name": "Kundennummer", "supported_entity": "CUSTOMER_ID",
				"patterns": []any{map[string]any{"name": "p", "regex": `1234567/K-\d+`, "score": 0.6}}}},
		})
		if len(out) != 2 {
			t.Fatalf("want 2 results, got %+v", out)
		}
		es, ee := runeSpan(t, text, "030 1234567")
		ks, ke := runeSpan(t, text, "/K-778812")
		if r := out[0]; r.EntityType != "PHONE_NUMBER" || r.Start != es || r.End != ee {
			t.Errorf("winner %+v", r)
		}
		r := out[1]
		if r.EntityType != "CUSTOMER_ID" || r.Start != ks || r.End != ke || r.Score != 0.6 || r.RecognitionMetadata["recognizer_name"] != "Kundennummer" {
			t.Errorf("uncovered part of the loser %+v, want CUSTOMER_ID [%d,%d)", r, ks, ke)
		}
		if e := r.AnalysisExplanation; e == nil || e.TextualExplanation == nil || !strings.Contains(*e.TextualExplanation, "overlapping result") {
			t.Errorf("explanation %+v does not say the span was cut", e)
		}
	})
	t.Run("ad-hoc finding over part of an e-mail wins", func(t *testing.T) {
		text := "Kunde Müller: jane@example.com/K-778812"
		engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
			return []analyzer.RecognizerResult{span(t, text, "jane@example.com", "EMAIL_ADDRESS", "EmailRecognizer", 1)}
		}}
		out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
			"text": text, "language": "en",
			"ad_hoc_recognizers": []any{map[string]any{"name": "Kundennummer", "supported_entity": "CUSTOMER_ID",
				"patterns": []any{map[string]any{"name": "p", "regex": `example\.com/K-\d+`, "score": 0.6}}}},
		})
		es, ee := runeSpan(t, text, "jane@")
		ks, ke := runeSpan(t, text, "example.com/K-778812")
		if len(out) != 2 || out[0].EntityType != "EMAIL_ADDRESS" || out[0].Start != es || out[0].End != ee ||
			out[1].EntityType != "CUSTOMER_ID" || out[1].Start != ks || out[1].End != ke {
			t.Fatalf("want EMAIL_ADDRESS [%d,%d) + CUSTOMER_ID [%d,%d), got %+v", es, ee, ks, ke, out)
		}
	})
	t.Run("engine finding loses", func(t *testing.T) {
		text := "Ref 4711-0301234567"
		engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
			return []analyzer.RecognizerResult{span(t, text, "4711-0301234567", "PHONE_NUMBER", "PhoneRecognizer", 0.5)}
		}}
		out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
			"text": text, "language": "en",
			"ad_hoc_recognizers": []any{map[string]any{"supported_entity": "REF",
				"patterns": []any{map[string]any{"name": "p", "regex": `Ref \d{4}-\d{3}`, "score": 0.9}}}},
		})
		if len(out) != 2 || out[0].EntityType != "REF" || out[0].Start != 0 || out[0].End != 12 ||
			out[1].EntityType != "PHONE_NUMBER" || out[1].Start != 12 || out[1].End != 19 {
			t.Fatalf("want REF [0,12) + PHONE_NUMBER [12,19), got %+v", out)
		}
	})
}

// Random findings: input coverage is preserved, outputs never overlap and
// each lies inside a same-type input.
func TestMergeFindings_NeverShrinksCoverage(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []rune("ab ü€\t1")
	recognizers := []string{"PatternA", "PatternB", "GLiNERRecognizer", "presidiocompat.adhoc.0"}
	entities := []string{"PERSON", "LOCATION", "PHONE_NUMBER", "POSTAL_CODE", "X"}
	for iter := 0; iter < 3000; iter++ {
		var tb strings.Builder
		for n := rng.Intn(30) + 1; n > 0; n-- {
			tb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		text := tb.String()
		bounds := []int{}
		for i := range text {
			bounds = append(bounds, i)
		}
		bounds = append(bounds, len(text))
		var in []finding
		for n := rng.Intn(6) + 1; n > 0; n-- {
			a, b := bounds[rng.Intn(len(bounds))], bounds[rng.Intn(len(bounds))]
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			in = append(in, finding{res: analyzer.RecognizerResult{
				Start: a, End: b,
				EntityType:     entities[rng.Intn(len(entities))],
				RecognizerName: recognizers[rng.Intn(len(recognizers))],
				Score:          float64(rng.Intn(5)+5) / 10,
			}})
		}
		out, err := mergeFindings(text, in, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		covered := make([]bool, len(text))
		for _, f := range out {
			if f.res.Start >= f.res.End || !utf8.RuneStart(text[f.res.Start]) || f.res.End < len(text) && !utf8.RuneStart(text[f.res.End]) {
				t.Fatalf("text %q: bad output span %+v", text, f.res)
			}
			for i := f.res.Start; i < f.res.End; i++ {
				if covered[i] {
					t.Fatalf("text %q: outputs overlap at %d: %+v", text, i, out)
				}
				covered[i] = true
			}
			inside := false
			for _, g := range in {
				if g.res.EntityType == f.res.EntityType && g.res.RecognizerName == f.res.RecognizerName &&
					g.res.Start <= f.res.Start && f.res.End <= g.res.End {
					inside = true
				}
			}
			if !inside {
				t.Fatalf("text %q: output %+v is not part of an input finding", text, f.res)
			}
		}
		for _, g := range in {
			for i := g.res.Start; i < g.res.End; {
				r, size := utf8.DecodeRuneInString(text[i:])
				if !unicode.IsSpace(r) && !covered[i] {
					t.Fatalf("text %q: byte %d of input %+v lost; in %+v, out %+v", text, i, g.res, in, out)
				}
				i += size
			}
		}
	}
}

func TestAnalyze_AdHocFindingsCap(t *testing.T) {
	h := New(Deps{Analyzer: &fakeAnalyzer{}})
	body := `{"text":"` + strings.Repeat("a ", maxAdHocFindings/2+1) + `","language":"en",` +
		`"ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"a","score":0.5}]},` +
		`{"supported_entity":"X","patterns":[{"name":"p","regex":"a","score":0.5}]}]}`
	rec := serve(t, h, http.MethodPost, "/analyze", body)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "split the text") {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAnalyze_RegexTimeBudget(t *testing.T) {
	s := newServer(Deps{Analyzer: &fakeAnalyzer{}})
	s.regexBudget = -time.Second // already spent
	text := strings.Repeat("abcd ", 2000)
	for name, body := range map[string]string{
		"pattern":   `{"text":"` + text + `","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"(a|b|c|d)+x","score":0.5}]}]}`,
		"deny list": `{"text":"` + text + `","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","deny_list":["abcdx"]}]}`,
	} {
		rec := serve(t, s, http.MethodPost, "/analyze", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "took longer than") {
			t.Errorf("%s: status %d: %s", name, rec.Code, rec.Body.String())
		}
	}
}

type slowAnalyzer struct{ d time.Duration }

func (a slowAnalyzer) Analyze(context.Context, string, analyzer.AnalysisConfig) ([]analyzer.RecognizerResult, error) {
	time.Sleep(a.d)
	return nil, nil
}

// Engine time is not regex time.
func TestAnalyze_RegexBudgetExcludesEngine(t *testing.T) {
	s := newServer(Deps{Analyzer: slowAnalyzer{300 * time.Millisecond}})
	s.regexBudget = 150 * time.Millisecond
	body := `{"text":"` + strings.Repeat("abcd ", 2000) + `","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"(a|b|c|d)+x","score":0.5}]}]}`
	if rec := serve(t, s, http.MethodPost, "/analyze", body); rec.Code != http.StatusOK {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}

// window's binary search must pick the same tokens as a linear scan.
func TestTextTokens_WindowMatchesLinearScan(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	alphabet := []rune("ab é,.-_\n1²")
	for iter := 0; iter < 2000; iter++ {
		var tb strings.Builder
		for n := rng.Intn(25); n > 0; n-- {
			tb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		toks := &textTokens{text: tb.String()}
		toks.build()
		for start := 0; start <= len(toks.text); start++ {
			got := toks.window(start, contextPrefixCount)
			var want []int
			if len(toks.starts) > 0 {
				idx := len(toks.ends) - 1
				for i := range toks.ends {
					if int(toks.ends[i]) > start {
						idx = i
						break
					}
				}
				for i := idx; i >= 0 && len(want) < contextPrefixCount+1; i-- {
					want = append(want, i)
				}
			}
			if len(got) != len(want) {
				t.Fatalf("%q at %d: got %v, want %v", toks.text, start, got, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("%q at %d: got %v, want %v", toks.text, start, got, want)
				}
			}
		}
	}
}

// A finding of an unrequested type can win a conflict and take a requested
// one with it; the handler re-asks the engine so the requested one survives.
func TestAnalyze_UnrequestedWinnerDoesNotHideRequestedFinding(t *testing.T) {
	text := "Follow #Jane Doe on Instagram"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{
			span(t, text, "#Jane", "ORGANIZATION", "SocialHandleRecognizer", 0.78),
			span(t, text, "Jane Doe", "PERSON", "DEAnomalyRecognizer", 0.6),
		}
	}}
	h := New(Deps{Analyzer: engine})
	out := analyzeOK(t, h, map[string]any{"text": text, "language": "de", "entities": []string{"PERSON"}})
	s, e := runeSpan(t, text, "Jane Doe")
	if len(out) != 1 || out[0].EntityType != "PERSON" || out[0].Start != s || out[0].End != e {
		t.Fatalf("want PERSON [%d,%d), got %+v", s, e, out)
	}
	if n := len(engine.cfgs); n != 2 || !engine.cfgs[0].RemoveConflicts || engine.cfgs[1].RemoveConflicts {
		t.Errorf("engine calls %+v, want one resolved, then one unresolved", engine.cfgs)
	}

	// Nothing dropped: one call.
	engine.cfgs = nil
	analyzeOK(t, h, map[string]any{"text": text, "language": "de", "entities": []string{"PERSON", "ORGANIZATION"}})
	if n := len(engine.cfgs); n != 1 || !engine.cfgs[0].RemoveConflicts {
		t.Errorf("engine calls %+v, want one resolved call", engine.cfgs)
	}
}

func TestAnalyze_UnrequestedWinnerDoesNotHideRequestedFinding_RealEngine(t *testing.T) {
	text := "Follow #Jane Doe on Instagram"
	out := analyzeOK(t, New(realDeps()), map[string]any{"text": text, "language": "de", "entities": []string{"PERSON"}})
	s, e := runeSpan(t, text, "Jane Doe")
	covered := false
	for _, r := range out {
		if r.EntityType == "PERSON" && r.Start <= s && e <= r.End {
			covered = true
		}
	}
	if !covered {
		t.Errorf("PERSON %q not covered: %+v", "Jane Doe", out)
	}
}

func TestMergeFindings_ChecksTheBudget(t *testing.T) {
	var in []finding
	for i := 0; i < budgetUnits+10; i++ {
		in = append(in, finding{res: analyzer.RecognizerResult{Start: i, End: i + 3, EntityType: "X", RecognizerName: "R", Score: 0.5}})
	}
	text := strings.Repeat("a", budgetUnits+20)
	spent := &matchBudget{ctx: context.Background(), deadline: time.Now().Add(-time.Second)}
	if _, err := mergeFindings(text, in, spent, nil); !errors.Is(err, errRegexBudget) {
		t.Errorf("err %v, want the budget error", err)
	}
}

// The budget is shared by all regex calls of a request: many cheap calls
// stop as surely as one long scan.
func TestAnalyze_BudgetBoundsManyRegexCalls(t *testing.T) {
	empty := `(?:` + strings.Repeat("a?", 100) + `){5}`
	text := strings.Repeat("x", 3000)
	findings := func(text string) []analyzer.RecognizerResult {
		var out []analyzer.RecognizerResult
		for i := 0; i+1 < len(text); i += 2 {
			out = append(out, analyzer.RecognizerResult{Start: i, End: i + 1, EntityType: "X", RecognizerName: "R", Score: 0.9})
		}
		return out
	}
	for name, body := range map[string]string{
		"empty matches":     `{"text":"` + text + `","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"` + empty + `","score":0.5}]}]}`,
		"allow per finding": `{"text":"` + text + `","language":"en","allow_list_match":"regex","allow_list":["` + empty + `c"]}`,
	} {
		s := newServer(Deps{Analyzer: &fakeAnalyzer{results: findings}})
		s.regexBudget = -time.Second // already spent
		rec := serve(t, s, http.MethodPost, "/analyze", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "took longer than") {
			t.Errorf("%s: status %d: %.200s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestAnalyze_CancelledRequestIsNotAnEmptyAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := `{"text":"` + strings.Repeat("ab ", 50000) + `","language":"en","ad_hoc_recognizers":[{"supported_entity":"X","patterns":[{"name":"p","regex":"(a|b)+x","score":0.5}]}]}`
	req := httptest.NewRequest(http.MethodPost, "/analyze", strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	New(Deps{Analyzer: &fakeAnalyzer{}}).ServeHTTP(rec, req)
	if rec.Code < 400 {
		t.Errorf("status %d: %s", rec.Code, rec.Body.String())
	}
}
