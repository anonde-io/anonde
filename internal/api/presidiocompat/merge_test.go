package presidiocompat

import (
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// A finding that loses a conflict to one that only partly overlaps it is
// not dropped whole: the part no survivor covers comes back, so merging
// the engine's findings with the ad-hoc ones never leaves text in the
// clear that one of them had found.
func TestAnalyze_PartialOverlapKeepsCoverage(t *testing.T) {
	t.Run("ad-hoc finding loses", func(t *testing.T) {
		text := "Kunde Müller: jane@example.com/K-778812"
		engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
			return []analyzer.RecognizerResult{span(t, text, "jane@example.com", "EMAIL_ADDRESS", "EmailRecognizer", 1)}
		}}
		out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
			"text": text, "language": "en", "return_decision_process": true,
			"ad_hoc_recognizers": []any{map[string]any{"name": "Kundennummer", "supported_entity": "CUSTOMER_ID",
				"patterns": []any{map[string]any{"name": "p", "regex": `example\.com/K-\d+`, "score": 0.6}}}},
		})
		if len(out) != 2 {
			t.Fatalf("want 2 results, got %+v", out)
		}
		es, ee := runeSpan(t, text, "jane@example.com")
		ks, ke := runeSpan(t, text, "/K-778812")
		if r := out[0]; r.EntityType != "EMAIL_ADDRESS" || r.Start != es || r.End != ee {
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

// mergeFindings, on random findings: every non-white-space byte an input
// finding covered is covered in the output, outputs never overlap, and
// each output lies inside an input finding of the same type and
// recognizer.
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
		out := mergeFindings(text, in, nil)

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

// textTokens.window finds the token at or after a position by binary
// search; it must pick the same tokens as a linear scan.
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
			// Linear: the first token ending after start (else the last
			// token), then the tokens before it, nearest first.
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
