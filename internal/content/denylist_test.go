package content

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

func denySurfaces(t *testing.T, text string, hits []analyzer.RecognizerResult) []string {
	t.Helper()
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		if h.EntityType != "DENY_LIST" || h.Score != 1.0 || h.RecognizerName != "DenyListScanner" {
			t.Fatalf("unexpected hit metadata: %+v", h)
		}
		out = append(out, text[h.Start:h.End])
	}
	return out
}

func TestDenyListMatcher_ExactOffsets(t *testing.T) {
	cases := []struct {
		name string
		text string
		deny []string
		want []string
	}{
		{"ascii", "Projekt STARFLEET startet", []string{"starfleet"}, []string{"STARFLEET"}},
		// The analyzer's own scanner returns " STARFLEE" for these two.
		{"sharp s before term", "STRAẞE: Projekt STARFLEET startet", []string{"starfleet"}, []string{"STARFLEET"}},
		{"dotted I before term", "İstanbul STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"kelvin sign before term", "\u212a STARFLEET", []string{"StarFleet"}, []string{"STARFLEET"}},
		{"growing rune before term", "Ⱥ STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"term contains the shifting rune", "Ecke STRAẞE 5", []string{"straße"}, []string{"STRAẞE"}},
		{"invalid byte before term", "\xff STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"ansi inside term", "x STAR\x1b[1mFLEET y", []string{"starfleet"}, []string{"STAR\x1b[1mFLEET"}},
		{"nested ansi inside term", "STRAẞE STAR\x1b[\x1b[1m1mFLEET", []string{"starfleet"}, []string{"STAR\x1b[\x1b[1m1mFLEET"}},
		{"overlapping occurrences are one hit", "aaa", []string{"aa"}, []string{"aaa"}},
		{"touching occurrences stay separate", "abab", []string{"ab"}, []string{"ab", "ab"}},
		{"duplicates and blanks", "ab ab", []string{" AB", "ab", "", "  "}, []string{"ab", "ab"}},
		{"substring match", "Hannover", []string{"ann"}, []string{"ann"}},
	}
	for _, tc := range cases {
		m := NewDenyListMatcher(tc.deny, nil)
		hits, err := m.Find(tc.text)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := denySurfaces(t, tc.text, hits); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: hits = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestNewDenyListMatcher_AllowWinsAndNilWhenEmpty(t *testing.T) {
	if m := NewDenyListMatcher(nil, nil); m != nil {
		t.Fatal("no terms must give a nil matcher")
	}
	if m := NewDenyListMatcher([]string{"", " "}, nil); m != nil {
		t.Fatal("blank terms must give a nil matcher")
	}
	if m := NewDenyListMatcher([]string{"STARFLEET"}, []string{" starfleet "}); m != nil {
		t.Fatal("a term on the allow list too must be dropped")
	}
	var nilMatcher *DenyListMatcher
	if hits, err := nilMatcher.Find("anything"); hits != nil || err != nil {
		t.Fatalf("nil matcher found %v, %v", hits, err)
	}
}

func TestDenyListMatcher_HitCapAcrossCalls(t *testing.T) {
	m := NewDenyListMatcher([]string{"a", "A", "a"}, nil) // one needle after de-dup
	if _, err := m.Find(strings.Repeat("a", MaxDenyListHits/2)); err != nil {
		t.Fatalf("first half: %v", err)
	}
	if _, err := m.Find(strings.Repeat("a", MaxDenyListHits/2)); err != nil {
		t.Fatalf("second half (exactly at the cap): %v", err)
	}
	if _, err := m.Find("a"); !errors.Is(err, ErrDenyListTooManyHits) {
		t.Fatalf("hit past the cap: err = %v, want ErrDenyListTooManyHits", err)
	}
}

func TestDenyListMatcher_NestingLimit(t *testing.T) {
	nest := func(depth int) string {
		s := "\x1b[1m"
		for i := 0; i < depth; i++ {
			s = "\x1b[" + s + "1m"
		}
		return s
	}
	m := NewDenyListMatcher([]string{"starfleet"}, nil)
	ok := "STAR" + nest(maxANSIPasses-1) + "FLEET"
	hits, err := m.Find(ok)
	if err != nil || len(hits) != 1 || ok[hits[0].Start:hits[0].End] != ok {
		t.Fatalf("depth %d: hits %+v, err %v", maxANSIPasses-1, hits, err)
	}
	if _, err := m.Find("STAR" + nest(maxANSIPasses) + "FLEET"); !errors.Is(err, ErrDenyListNestedEscapes) {
		t.Fatalf("depth %d: err = %v, want ErrDenyListNestedEscapes", maxANSIPasses, err)
	}
}

func r(start, end int, typ string, score float64) analyzer.RecognizerResult {
	return analyzer.RecognizerResult{Start: start, End: end, EntityType: typ, Score: score, RecognizerName: typ + "Rec"}
}

func TestMergeDenyListFindings_NeverShrinksCoverage(t *testing.T) {
	deny := func(s, e int) analyzer.RecognizerResult {
		return analyzer.RecognizerResult{Start: s, End: e, Score: 1, EntityType: "DENY_LIST", RecognizerName: "DenyListScanner"}
	}
	person := r(5, 18, "PERSON", 0.85)
	url := r(40, 80, "URL", 0.6)
	cases := []struct {
		name     string
		findings []analyzer.RecognizerResult
		hits     []analyzer.RecognizerResult
		want     []analyzer.RecognizerResult
	}{
		{"no hits returns findings", []analyzer.RecognizerResult{person}, nil, []analyzer.RecognizerResult{person}},
		{"hit inside finding keeps finding", []analyzer.RecognizerResult{person, url},
			[]analyzer.RecognizerResult{deny(12, 18), deny(70, 76)},
			[]analyzer.RecognizerResult{person, url}},
		{"hit equal to finding keeps finding", []analyzer.RecognizerResult{person},
			[]analyzer.RecognizerResult{deny(5, 18)}, []analyzer.RecognizerResult{person}},
		{"hit straddling finding edge unions", []analyzer.RecognizerResult{person},
			[]analyzer.RecognizerResult{deny(15, 25)}, []analyzer.RecognizerResult{deny(5, 25)}},
		{"hit containing finding unions", []analyzer.RecognizerResult{person},
			[]analyzer.RecognizerResult{deny(0, 30)}, []analyzer.RecognizerResult{deny(0, 30)}},
		{"hit bridging two findings unions all", []analyzer.RecognizerResult{person, r(20, 30, "STREET_ADDRESS", 0.8)},
			[]analyzer.RecognizerResult{deny(16, 22)}, []analyzer.RecognizerResult{deny(5, 30)}},
		{"overlapping hits union", nil,
			[]analyzer.RecognizerResult{deny(0, 4), deny(2, 9)}, []analyzer.RecognizerResult{deny(0, 9)}},
		{"untouched finding unchanged", []analyzer.RecognizerResult{person, url},
			[]analyzer.RecognizerResult{deny(30, 35)}, []analyzer.RecognizerResult{person, deny(30, 35), url}},
	}
	for _, tc := range cases {
		got := MergeDenyListFindings(tc.findings, tc.hits)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
		covered := func(rs []analyzer.RecognizerResult) map[int]bool {
			m := map[int]bool{}
			for _, x := range rs {
				for i := x.Start; i < x.End; i++ {
					m[i] = true
				}
			}
			return m
		}
		out := covered(got)
		for i := range covered(append(append([]analyzer.RecognizerResult(nil), tc.findings...), tc.hits...)) {
			if !out[i] {
				t.Fatalf("%s: byte %d lost coverage", tc.name, i)
			}
		}
	}
}
