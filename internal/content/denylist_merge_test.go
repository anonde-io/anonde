package content

import (
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/anonde-io/anonde/analyzer"
)

// A periodic term over a long run has one overlapping occurrence per byte.
// They are one finding, not one each: 1 MB of "a" with a 100-letter term
// gives a single finding over the whole text instead of failing the request
// with ErrDenyListTooManyHits.
func TestDenyListMatcher_OverlappingHitsAreOneFinding(t *testing.T) {
	text := strings.Repeat("a", 1<<20)
	m := NewDenyListMatcher([]string{strings.Repeat("a", 100)}, nil)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	hits, err := m.Find(text)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(hits) != 1 || hits[0].Start != 0 || hits[0].End != len(text) {
		t.Fatalf("got %d hits (first %+v), want one over the whole text", len(hits), hits[:min(len(hits), 1)])
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 8<<20 {
		t.Fatalf("Find allocated %d bytes for one finding", alloc)
	}
}

// findPerHit is Find as it was before overlapping occurrences were merged:
// one finding per occurrence. The reference for the equivalence test.
func findPerHit(d *DenyListMatcher, text string) []analyzer.RecognizerResult {
	view := text
	var chain OffsetChain
	for strings.IndexByte(view, 0x1b) >= 0 {
		stripped, m := StripANSIMapped(view)
		if m == nil {
			break
		}
		chain = append(OffsetChain{m}, chain...)
		view = stripped
	}
	lower, lm := lowerMapped(view)
	chain = append(OffsetChain{lm}, chain...)
	var out []analyzer.RecognizerResult
	for _, needle := range d.needles {
		for from := 0; from < len(lower); {
			i := strings.Index(lower[from:], needle)
			if i < 0 {
				break
			}
			pos := from + i
			start, end := chain.Span(pos, pos+len(needle))
			out = append(out, analyzer.RecognizerResult{Start: start, End: end, Score: 1.0,
				EntityType: denyListEntity, RecognizerName: denyListRecognizer})
			from = pos + 1
		}
	}
	return out
}

// Merging overlapping occurrences in Find changes nothing a caller sees:
// MergeDenyListFindings returns exactly what it returned from one finding
// per occurrence, with and without other findings around, through case
// mapping that changes byte lengths and through ANSI escapes.
func TestDenyListMatcher_MergedHitsMergeTheSame(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "b", "A", "ẞ", "ß", "İ", "i", " ", "\x1b[1m", "\x1b[0m", "-"}
	terms := []string{"a", "aa", "aba", "ab", "ba", "ss", "ß", "i̇", "a a", "aaa"}
	for n := 0; n < 4000; n++ {
		var b strings.Builder
		for k := rng.Intn(24); k >= 0; k-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		text := b.String()
		var deny []string
		for k := rng.Intn(3); k >= 0; k-- {
			deny = append(deny, terms[rng.Intn(len(terms))])
		}
		m := NewDenyListMatcher(deny, nil)
		if m == nil {
			continue
		}
		got, err := m.Find(text)
		if err != nil {
			t.Fatal(err)
		}
		want := findPerHit(m, text)

		// Random non-overlapping findings, as Analyze returns them.
		var findings []analyzer.RecognizerResult
		for pos := 0; pos < len(text); {
			start := pos + rng.Intn(4)
			end := start + 1 + rng.Intn(5)
			if end > len(text) {
				break
			}
			if rng.Intn(2) == 0 {
				findings = append(findings, analyzer.RecognizerResult{Start: start, End: end, Score: 0.5, EntityType: "PERSON"})
			}
			pos = end
		}
		for _, fs := range [][]analyzer.RecognizerResult{nil, findings} {
			a := MergeDenyListFindings(fs, got)
			w := MergeDenyListFindings(fs, want)
			if len(want) == 0 && len(got) == 0 {
				continue
			}
			if !reflect.DeepEqual(a, w) {
				t.Fatalf("text %q deny %q findings %+v:\nmerged hits %+v -> %+v\nper-hit     %+v -> %+v", text, deny, fs, got, a, want, w)
			}
		}
	}
}

// 255 periodic terms ("aa" up to 256 "a"s, the most a request may send)
// over 10 MiB of "a": each term occurs at almost every byte. A search from
// every byte took about 15 to 20 s of CPU per request here on an arm64
// laptop; the scan takes each term's run in one pass. The bound sits far
// from both.
func TestDenyListMatcher_PeriodicTermsStayFast(t *testing.T) {
	text := strings.Repeat("a", 10<<20)
	terms := make([]string, 0, 255)
	for n := 2; n <= 256; n++ {
		terms = append(terms, strings.Repeat("a", n))
	}
	m := NewDenyListMatcher(terms, nil)
	start := time.Now()
	hits, err := m.Find(text)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(hits) != len(terms) {
		t.Fatalf("got %d findings, want one per term", len(hits))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("255 periodic terms over 10 MiB took %v", d)
	}
}
