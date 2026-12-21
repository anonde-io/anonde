package analyzer

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Occurrences that overlap or touch, of one term or of several, become one
// DENY_LIST finding over their union; separate ones stay separate.
func TestScanDenyList_MergesOverlappingAndTouchingHits(t *testing.T) {
	cases := []struct {
		name, text string
		deny       []string
		want       []string
	}{
		{"touching hits of one term", "x abab y", []string{"ab"}, []string{"abab"}},
		{"overlapping hits of two terms", "x abc y", []string{"ab", "bc"}, []string{"abc"}},
		{"touching hits of two terms", "x abcd y", []string{"ab", "cd"}, []string{"abcd"}},
		{"one term inside another", "x abcd y", []string{"abcd", "bc"}, []string{"abcd"}},
		{"separate hits stay separate", "ab x ab", []string{"ab"}, []string{"ab", "ab"}},
		{"after a length-changing rune", "ẞ STARSTAR x", []string{"star"}, []string{"STARSTAR"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scanDenyList(tc.text, tc.deny, nil)
			var surf []string
			for _, r := range got {
				surf = append(surf, tc.text[r.Start:r.End])
				if r.EntityType != "DENY_LIST" || r.Score != 1.0 || r.RecognizerName != "DenyListScanner" {
					t.Fatalf("finding %+v: want DENY_LIST / 1.0 / DenyListScanner", r)
				}
			}
			if strings.Join(surf, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("got %q, want %q (%+v)", surf, tc.want, got)
			}
		})
	}
}

// Memory grows with the number of separate spans, not with the number of
// hits: 1 MB of "a" with a 100-letter term has about a million overlapping
// occurrences and must give one finding, without a finding per hit in
// between. Nothing is capped: every byte is covered.
func TestScanDenyList_MemoryBoundedOnPeriodicText(t *testing.T) {
	text := strings.Repeat("a", 1<<20)
	term := strings.Repeat("a", 100)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := scanDenyList(text, []string{term}, nil)
	runtime.ReadMemStats(&after)
	if len(got) != 1 || got[0].Start != 0 || got[0].End != len(text) {
		t.Fatalf("got %d findings (first %+v), want one over the whole text", len(got), got[:min(len(got), 1)])
	}
	// The lower-cased copy may cost one text length; a finding per hit
	// costs tens of MB.
	alloc := after.TotalAlloc - before.TotalAlloc
	t.Logf("1 MB of \"a\", 100-letter term: %d bytes allocated", alloc)
	if alloc > 8<<20 {
		t.Fatalf("scanDenyList allocated %d bytes for one merged finding", alloc)
	}
}

// The deny scan runs after the allow list now, so the allow list must keep
// its old effect on deny hits: a term in both lists is not redacted. A merged
// deny span is never dropped by the allow list, even when its text happens to
// equal an allowed term.
func TestAnalyze_DenyAndAllowListsTogether(t *testing.T) {
	engine := NewAnalyzerEngine(NewRecognizerRegistry())
	run := func(text string, deny, allow []string) []RecognizerResult {
		t.Helper()
		out, err := engine.Analyze(context.Background(), text, AnalysisConfig{
			DenyList: deny, AllowList: allow, RemoveConflicts: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := run("codename STARFLEET here", []string{"starfleet"}, []string{" Starfleet "}); len(got) != 0 {
		t.Fatalf("a term on both lists was redacted: %+v", got)
	}
	got := run("x aa y", []string{"a"}, []string{"aa"})
	if len(got) != 1 || got[0].Start != 2 || got[0].End != 4 {
		t.Fatalf("merged deny span over \"aa\" = %+v, want one finding [2:4]", got)
	}
}

// 255 periodic terms ("aa" up to 256 "a"s) over 10 MiB of "a": each term
// occurs at almost every byte. A search from every byte takes about 15 to
// 20 s of CPU here on an arm64 laptop; the scan takes each term's run in one pass. The
// bound sits far from both.
func TestScanDenyList_PeriodicTermsStayFast(t *testing.T) {
	text := strings.Repeat("a", 10<<20)
	terms := make([]string, 0, 255)
	for n := 2; n <= 256; n++ {
		terms = append(terms, strings.Repeat("a", n))
	}
	start := time.Now()
	got := scanDenyList(text, terms, nil)
	if len(got) != 1 || got[0].Start != 0 || got[0].End != len(text) {
		t.Fatalf("got %d findings, want one over the whole text", len(got))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("255 periodic terms over 10 MiB took %v", d)
	}
}
