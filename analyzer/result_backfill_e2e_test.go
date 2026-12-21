package analyzer_test

// End-to-end tests for coverage-preserving conflict resolution through the
// default patterns-only engine (anonde.DefaultAnalyzerEngine). They live in
// the external test package because the engine wiring imports analyzer.
//
// All identifiers are synthetic: generated from random digits and checked
// against the engine's own recognizers at test time.

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// backfillCovered reports which bytes of text the findings cover.
func backfillCovered(text string, fs []analyzer.RecognizerResult) []bool {
	cov := make([]bool, len(text))
	for _, f := range fs {
		for i := f.Start; i < f.End && i < len(cov); i++ {
			if i >= 0 {
				cov[i] = true
			}
		}
	}
	return cov
}

// backfillLeaks returns the letters and digits of text[s:e] left uncovered.
func backfillLeaks(text string, s, e int, cov []bool) string {
	var out []rune
	for i, r := range text[s:e] {
		if (unicode.IsLetter(r) || unicode.IsDigit(r)) && !cov[s+i] {
			out = append(out, r)
		}
	}
	return string(out)
}

// TestEngine_ConflictsNeverUncoverPII runs the plan's reproductions through
// the default engine. Before the coverage rule each one left part of the PII
// in clear text; now every letter and digit of it is covered, and the part
// the winner does not cover keeps the loser's type.
func TestEngine_ConflictsNeverUncoverPII(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	cases := []struct {
		name, text, lang string
		deny             []string
		threshold        float64
		pii              string // must be covered whole
		rest             string // the loser's leftover, must carry restType
		restType         string
	}{
		{"deny term inside a name", "Die Patientin Anna Schulz wurde aufgenommen.", "de", []string{"Anna"}, 0.3, "Anna Schulz", "Schulz", "PERSON"},
		{"deny surname after a title", "Herr Thomas Becker", "de", []string{"Becker"}, 0.3, "Thomas Becker", "Thomas", "PERSON"},
		{"SIN then a street", "SIN 712 345 677 Main Street", "en", nil, 0.3, "712 345 677 Main Street", "Main Street", "STREET_ADDRESS"},
		{"full-width phone", "＋４９１－５５８．７４９－８３１７", "de", nil, 0.3, "＋４９１－５５８．７４９－８３１７", "７４９－８３１７", "PHONE_NUMBER"},
		{"UUID below the server threshold", "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20", "en", nil, 0, "Kowalczyk", "Kowalczyk", "PERSON"},
		{"deny term inside a name that runs into a UUID", "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20", "en", []string{"Kowal"}, 0, "Kowalczyk-cafebabe-", "czyk-cafebabe-", "PERSON"},
		{"social handle inside a name", "Follow #Jane Doe on Instagram", "de", nil, 0.3, "Jane Doe", "Doe", "PERSON"},
		{"Aadhaar on a UUID's last group", "request 123e4567-e89b-12d3-a456-426614174000 done", "en", nil, 0.3, "123e4567-e89b-12d3-a456-426614174000", "123e4567-e89b-12d3-a456", "UUID"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := eng.Analyze(context.Background(), c.text, analyzer.AnalysisConfig{
				Language: c.lang, ScoreThreshold: c.threshold, RemoveConflicts: true, DenyList: c.deny,
			})
			if err != nil {
				t.Fatal(err)
			}
			cov := backfillCovered(c.text, res)
			s := strings.Index(c.text, c.pii)
			if leak := backfillLeaks(c.text, s, s+len(c.pii), cov); leak != "" {
				t.Errorf("%q left in clear text of %q; findings %+v", leak, c.pii, res)
			}
			rs := strings.Index(c.text, c.rest)
			re := rs + len(c.rest)
			typed := false
			for _, f := range res {
				if f.Start <= rs && re <= f.End && f.EntityType == c.restType {
					typed = true
				}
			}
			if !typed {
				t.Errorf("%q is not covered by one %s finding; findings %+v", c.rest, c.restType, res)
			}
			for i := 1; i < len(res); i++ {
				if res[i].Start < res[i-1].End {
					t.Errorf("overlapping findings %+v and %+v", res[i-1], res[i])
				}
			}
		})
	}
}

// backfillLuhn appends the Luhn check digit to payload.
func backfillLuhn(payload string) string {
	sum, double := 0, true
	for i := len(payload) - 1; i >= 0; i-- {
		d := int(payload[i] - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return payload + string(rune('0'+(10-sum%10)%10))
}

func backfillDigits(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + r.Intn(10))
	}
	return string(b)
}

// TestEngine_TiePairsAreDeterministic: an exact tie (same span, same score,
// two types) used to get whichever label the concurrent recognizers delivered
// first. For each tie pair seen on the bench corpora (plus ZA_ID/CREDIT_CARD,
// which needs a synthetic input), the test first finds a synthetic value the
// raw engine reports under both types at one score, then runs the engine 31
// times and requires one label, the one SortResults' tie-break picks:
// validated-structured first, then the entity type in byte order.
func TestEngine_TiePairsAreDeterministic(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	r := rand.New(rand.NewSource(42))
	cases := []struct {
		a, b, want string
		lang, tmpl string
		value      func() string
	}{
		{"AU_ACN", "AU_TFN", "AU_ACN", "en", "   - Passport Number: %s\n   - Security Code: x\n",
			func() string { return backfillDigits(r, 9) }},
		{"UK_NHS", "PHONE_NUMBER", "UK_NHS", "en", "Social Security Number: %s\nDriver's License: X\n",
			func() string { d := backfillDigits(r, 10); return d[:3] + " " + d[3:6] + " " + d[6:] }},
		{"UK_NHS", "AU_MEDICARE", "AU_MEDICARE", "en", "coverage for a company.\n\n%s, Bowcott\n",
			func() string { return backfillDigits(r, 10) }},
		{"ZA_ID_NUMBER", "CREDIT_CARD", "ZA_ID_NUMBER", "en", "Reference %s on file.\n",
			func() string {
				return backfillLuhn(fmt.Sprintf("%02d%02d%02d%04d%d8", r.Intn(100), 1+r.Intn(12), 1+r.Intn(28), r.Intn(10000), r.Intn(3)))
			}},
		{"US_SSN", "ID", "ID", "en", "4. Member ID: %s\n   Passport Number: x\n",
			func() string { d := backfillDigits(r, 9); return d[:3] + "-" + d[3:5] + "-" + d[5:] }},
		{"IN_PASSPORT", "ID", "ID", "en", "  - ID: %s\n  - Passport: x\n",
			func() string { return string(rune('A'+r.Intn(26))) + backfillDigits(r, 7) }},
	}
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.a+"/"+c.b, func(t *testing.T) {
			var text string
			var vs, ve int
			for try := 0; try < 5000 && text == ""; try++ {
				v := c.value()
				cand := fmt.Sprintf(c.tmpl, v)
				s := strings.Index(cand, v)
				raw, err := eng.Analyze(ctx, cand, analyzer.AnalysisConfig{Language: c.lang, ScoreThreshold: 0.3})
				if err != nil {
					t.Fatal(err)
				}
				scores := map[string]float64{}
				top := 0.0
				for _, f := range raw {
					if f.Start < s+len(v) && f.End > s && f.Score > top {
						top = f.Score
					}
					if f.Start == s && f.End == s+len(v) {
						scores[f.EntityType] = f.Score
					}
				}
				sa, okA := scores[c.a]
				sb, okB := scores[c.b]
				if okA && okB && sa == sb && sa == top {
					text, vs, ve = cand, s, s+len(v)
				}
			}
			if text == "" {
				t.Fatalf("no synthetic value gave a %s/%s tie: the test data no longer exercises the tie", c.a, c.b)
			}
			for run := 0; run < 31; run++ {
				res, err := eng.Analyze(ctx, text, analyzer.AnalysisConfig{Language: c.lang, ScoreThreshold: 0.3, RemoveConflicts: true})
				if err != nil {
					t.Fatal(err)
				}
				label := ""
				for _, f := range res {
					if f.Start == vs && f.End == ve {
						label = f.EntityType
					}
				}
				if label != c.want {
					t.Fatalf("run %d: %q labelled %q, want %q; findings %+v", run, text[vs:ve], label, c.want, res)
				}
			}
		})
	}
}
