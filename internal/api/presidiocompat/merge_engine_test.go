package presidiocompat

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/anonde-io/anonde/analyzer"
)

// A UUID that loses to an overlapping finding keeps only the bytes no other
// finding covers, as in the engine: the PERSON leftover between the UUID's
// head and the Aadhaar number on its last group is reported as PERSON, not
// as UUID. The UUID and PERSON findings come from ad-hoc recognizers, so
// the conflict is resolved by mergeFindings, not by the engine.
func TestAnalyze_LeftoverLabelsMatchTheEngine(t *testing.T) {
	text := "123e4567-e89b-12d3-a456-426614174000"
	engine := &fakeAnalyzer{results: func(text string) []analyzer.RecognizerResult {
		return []analyzer.RecognizerResult{span(t, text, "426614174000", "IN_AADHAAR", "INAadhaarRecognizer", 1)}
	}}
	out := analyzeOK(t, New(Deps{Analyzer: engine}), map[string]any{
		"text": text, "language": "en", "score_threshold": 0,
		"ad_hoc_recognizers": []any{
			map[string]any{"name": "uuid", "supported_entity": "UUID",
				"patterns": []any{map[string]any{"name": "p", "regex": `[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`, "score": 0.3}}},
			map[string]any{"name": "person", "supported_entity": "PERSON",
				"patterns": []any{map[string]any{"name": "p", "regex": `567-e89b-12d3-a456-426614174`, "score": 0.25}}},
		},
	})
	want := []struct {
		entity     string
		start, end int
	}{{"UUID", 0, 5}, {"PERSON", 5, 24}, {"IN_AADHAAR", 24, 36}}
	if len(out) != len(want) {
		t.Fatalf("got %+v, want %+v", out, want)
	}
	for i, w := range want {
		if out[i].EntityType != w.entity || out[i].Start != w.start || out[i].End != w.end {
			t.Errorf("result %d = %s [%d,%d), want %s [%d,%d); all %+v", i, out[i].EntityType, out[i].Start, out[i].End, w.entity, w.start, w.end, out)
		}
	}
	ref := analyzer.RemoveConflicts([]analyzer.RecognizerResult{
		{Start: 0, End: 36, EntityType: "UUID", RecognizerName: "UUIDRecognizer", Score: 0.3},
		{Start: 5, End: 33, EntityType: "PERSON", RecognizerName: "ENAnomalyRecognizer", Score: 0.25},
		{Start: 24, End: 36, EntityType: "IN_AADHAAR", RecognizerName: "INAadhaarRecognizer", Score: 1},
	})
	if len(ref) != len(want) || ref[0].End != 5 || ref[1].EntityType != "PERSON" || ref[1].End != 24 {
		t.Errorf("engine resolver gives %+v; the test no longer matches it", ref)
	}
}

// mergeFindings returns exactly what the engine's resolver returns, minus
// leftover stretches (outputs that are not inputs) that are only white
// space, so /presidio/analyze labels
// every byte as the native API does. Each output keeps the display name of
// an input of its type, score and recognizer that contains it.
func TestMergeFindings_MatchesTheEngineResolver(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	alphabet := []rune("ab ü€\t1\n")
	recognizers := []string{"PatternA", "PatternB", "GLiNERRecognizer", "UUIDRecognizer", "presidiocompat.adhoc.0"}
	entities := []string{"PERSON", "LOCATION", "PHONE_NUMBER", "UUID", "GEO_COORDINATES", "X"}
	for iter := 0; iter < 3000; iter++ {
		var tb strings.Builder
		for n := rng.Intn(30) + 1; n > 0; n-- {
			tb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		text := tb.String()
		var bounds []int
		for i := range text {
			bounds = append(bounds, i)
		}
		bounds = append(bounds, len(text))
		var in []finding
		for n := rng.Intn(7) + 1; n > 0; n-- {
			a, b := bounds[rng.Intn(len(bounds))], bounds[rng.Intn(len(bounds))]
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			res := analyzer.RecognizerResult{
				Start: a, End: b,
				EntityType:     entities[rng.Intn(len(entities))],
				RecognizerName: recognizers[rng.Intn(len(recognizers))],
				Score:          float64(rng.Intn(4)+2) / 10,
			}
			in = append(in, finding{res: res, display: "d:" + res.RecognizerName})
		}
		if len(in) == 0 {
			continue
		}
		raw := make([]analyzer.RecognizerResult, len(in))
		for i, f := range in {
			raw[i] = f.res
		}
		isInput := make(map[analyzer.RecognizerResult]int)
		for _, r := range raw {
			isInput[r]++
		}
		var want []analyzer.RecognizerResult
		for _, r := range analyzer.RemoveConflicts(append([]analyzer.RecognizerResult(nil), raw...)) {
			if isInput[r] > 0 {
				isInput[r]--
				want = append(want, r)
				continue
			}
			if strings.TrimSpace(text[r.Start:r.End]) != "" {
				// A leftover piece loses an edge run of white space that
				// holds a line break, as in the engine.
				body := text[r.Start:r.End]
				lead := body[:len(body)-len(strings.TrimLeftFunc(body, unicode.IsSpace))]
				trail := body[len(strings.TrimRightFunc(body, unicode.IsSpace)):]
				const breaks = "\n\r\v\f\u0085\u2028\u2029"
				if strings.ContainsAny(lead, breaks) {
					r.Start += len(lead)
				}
				if strings.ContainsAny(trail, breaks) {
					r.End -= len(trail)
				}
				want = append(want, r)
			}
		}
		out, err := mergeFindings(text, in, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) != len(want) {
			t.Fatalf("text %q in %+v:\n got %+v\nwant %+v", text, raw, out, want)
		}
		for i := range want {
			if out[i].res != want[i] {
				t.Fatalf("text %q in %+v:\n got %+v\nwant %+v", text, raw, out[i].res, want[i])
			}
			if out[i].display != "d:"+want[i].RecognizerName {
				t.Fatalf("output %+v has display %q", out[i].res, out[i].display)
			}
		}
	}
}

// A leftover piece loses its edge line break, so /presidio/anonymize does
// not replace the line break with the piece and join the two lines.
func TestMergeFindings_LeftoverWithoutEdgeLineBreak(t *testing.T) {
	text := "node 128.248\n2026-02-23T12:32:55Z WARN"
	nl := len("node 128.248")
	in := []finding{
		{res: analyzer.RecognizerResult{Start: 5, End: nl + 5, Score: 0.4, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"}, display: "phone"},
		{res: analyzer.RecognizerResult{Start: nl + 1, End: nl + 21, Score: 0.85, EntityType: "DATE_TIME", RecognizerName: "DateTimeRecognizer"}, display: "date"},
	}
	out, err := mergeFindings(text, in, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || text[out[0].res.Start:out[0].res.End] != "128.248" || out[0].res.EntityType != "PHONE_NUMBER" {
		t.Fatalf("got %+v, want PHONE_NUMBER \"128.248\" then the DATE_TIME", out)
	}
}
