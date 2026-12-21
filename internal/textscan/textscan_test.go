package textscan

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// naiveRuns is the reference: every occurrence by a search from each byte,
// overlapping ones joined.
func naiveRuns(h, n string) [][2]int {
	var out [][2]int
	if n == "" {
		return nil
	}
	for from := 0; from < len(h); {
		i := strings.Index(h[from:], n)
		if i < 0 {
			break
		}
		pos := from + i
		if k := len(out); k > 0 && out[k-1][1] > pos {
			out[k-1][1] = pos + len(n)
		} else {
			out = append(out, [2]int{pos, pos + len(n)})
		}
		from = pos + 1
	}
	return out
}

func runs(h, n string) [][2]int {
	var out [][2]int
	OverlapRuns(h, n, func(s, e int) bool {
		out = append(out, [2]int{s, e})
		return true
	})
	return out
}

func TestOverlapRuns_MatchesNaiveSearch(t *testing.T) {
	cases := []struct{ h, n string }{
		{"aaa", "aa"}, {"aaaa", "aa"}, {"abab", "ab"}, {"ababab", "aba"},
		{"aabaabaa", "aabaa"}, {"abcabcab", "abcab"}, {"xaaxaa", "aa"},
		{"aaaaaaaaab", "aaa"}, {"ab", "abc"}, {"", "a"}, {"a", ""},
		{"ẞẞẞ", "ẞẞ"}, {"aabaabaabaa", "aabaa"},
	}
	for _, c := range cases {
		if got, want := runs(c.h, c.n), naiveRuns(c.h, c.n); !reflect.DeepEqual(got, want) {
			t.Errorf("OverlapRuns(%q, %q) = %v, want %v", c.h, c.n, got, want)
		}
	}
	rng := rand.New(rand.NewSource(1))
	for k := 0; k < 200000; k++ {
		alpha := "ab"
		if k%3 == 0 {
			alpha = "abc"
		}
		mk := func(n int) string {
			b := make([]byte, n)
			for i := range b {
				b[i] = alpha[rng.Intn(len(alpha))]
			}
			return string(b)
		}
		h, n := mk(rng.Intn(40)), mk(1+rng.Intn(7))
		if got, want := runs(h, n), naiveRuns(h, n); !reflect.DeepEqual(got, want) {
			t.Fatalf("OverlapRuns(%q, %q) = %v, want %v", h, n, got, want)
		}
	}
}

func TestOverlapRuns_StopsWhenFnReturnsFalse(t *testing.T) {
	calls := 0
	OverlapRuns("ab ab ab", "ab", func(int, int) bool { calls++; return false })
	if calls != 1 {
		t.Fatalf("fn called %d times after returning false, want 1", calls)
	}
}

func TestPeriod(t *testing.T) {
	for s, want := range map[string]int{"a": 1, "aa": 1, "ab": 2, "aba": 2, "abab": 2, "aabaa": 3, "abcab": 3, "abc": 3} {
		if got := period(s); got != want {
			t.Errorf("period(%q) = %d, want %d", s, got, want)
		}
	}
}

// A periodic term over a long run of its own period is one run, found
// without a search per byte. 255 terms ("aa" up to 256 "a"s) over 16 MiB of
// "a": a search from every byte makes about 4 billion strings.Index calls
// here, minutes of CPU; the run extension compares each term's run once.
// The bound sits far from both.
func TestOverlapRuns_LinearOnPeriodicText(t *testing.T) {
	h := strings.Repeat("a", 16<<20)
	start := time.Now()
	for m := 2; m <= 256; m++ {
		got := runs(h, h[:m])
		if len(got) != 1 || got[0] != [2]int{0, len(h)} {
			t.Fatalf("term of %d: runs %v, want one over the whole text", m, got[:min(len(got), 2)])
		}
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("255 terms over 16 MiB took %v", d)
	}
}
