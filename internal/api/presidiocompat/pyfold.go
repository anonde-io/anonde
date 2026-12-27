package presidiocompat

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Case-insensitive matching as Python's `regex` module does it: under
// IGNORECASE a character matches a literal or set when one of its cases is
// in it (a negated set: when none is). Cases are the simple case-folding
// orbit (unicode.SimpleFold) except pyFoldExceptions: the Turkish i letters
// (not an equivalence, so RE2 folding cannot express it) and two Greek
// letters and a ligature Python pairs with their compatibility twins. Under
// the ASCII flag only ASCII letters have a second case.
//
// Code points newer than Go's Unicode tables are left out on both sides, as
// for \w. RE2's folding is never used: the translator spells every literal
// and set as an explicit case-sensitive class (TestPyAllCases_MatchPython
// checks this against `regex`).

// pyFoldExceptions maps a code point to its cases where `regex` (2026.12.19)
// differs from Go's SimpleFold orbit. Generated from
// regex._regex.get_all_cases.
var pyFoldExceptions = map[rune][]rune{
	0x0049: {0x0049, 0x0069, 0x0131},
	0x0069: {0x0049, 0x0069, 0x0130},
	0x0130: {0x0069, 0x0130},
	0x0131: {0x0049, 0x0131},
	0x0390: {0x0390, 0x1FD3},
	0x03B0: {0x03B0, 0x1FE3},
	0x1FD3: {0x0390, 0x1FD3},
	0x1FE3: {0x03B0, 0x1FE3},
	0xFB05: {0xFB05, 0xFB06},
	0xFB06: {0xFB05, 0xFB06},
}

// foldCaseLimit bounds the scan for cased code points; Go's tables have none
// above it.
const foldCaseLimit = 0x20000

var (
	pyFoldOnce  sync.Once
	pyFoldRunes []rune // every code point with a second case, sorted
)

func pyAllCases(r rune, ascii bool) []rune {
	if ascii {
		switch {
		case 'a' <= r && r <= 'z':
			return []rune{r - 0x20, r}
		case 'A' <= r && r <= 'Z':
			return []rune{r, r + 0x20}
		}
		return []rune{r}
	}
	if cs, ok := pyFoldExceptions[r]; ok {
		return cs
	}
	out := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		out = append(out, f)
	}
	slices.Sort(out)
	return out
}

func foldRunes() []rune {
	pyFoldOnce.Do(func() {
		for r := rune(0); r < foldCaseLimit; r++ {
			if _, ok := pyFoldExceptions[r]; ok || unicode.SimpleFold(r) != r {
				pyFoldRunes = append(pyFoldRunes, r)
			}
		}
		for r := range pyFoldExceptions {
			if r >= foldCaseLimit {
				pyFoldRunes = append(pyFoldRunes, r)
			}
		}
		slices.Sort(pyFoldRunes)
	})
	return pyFoldRunes
}

// foldClosure returns, as sorted disjoint [lo, hi] pairs, every code point
// with a case in cls (cls plus the cases of its members).
func foldClosure(cls []rune, ascii bool) []rune {
	ps := pairsOf(cls)
	in := func(r rune) bool {
		_, found := slices.BinarySearchFunc(ps, r, func(p [2]rune, r rune) int {
			switch {
			case p[1] < r:
				return -1
			case p[0] > r:
				return 1
			}
			return 0
		})
		return found
	}
	var add []rune
	if ascii {
		for r := 'A'; r <= 'z'; r++ {
			if cs := pyAllCases(r, true); len(cs) > 1 && in(r) {
				add = append(add, cs...)
			}
		}
	} else {
		for _, r := range foldRunes() {
			if in(r) {
				add = append(add, pyAllCases(r, false)...)
			}
		}
	}
	if len(add) == 0 {
		return cls
	}
	out := slices.Clone(cls)
	for _, r := range add {
		out = append(out, r, r)
	}
	return normalizePairs(out)
}

func pairsOf(cls []rune) [][2]rune {
	out := make([][2]rune, len(cls)/2)
	for i := range out {
		out[i] = [2]rune{cls[2*i], cls[2*i+1]}
	}
	return out
}

func normalizePairs(cls []rune) []rune {
	ps := pairsOf(cls)
	slices.SortFunc(ps, func(a, b [2]rune) int { return int(a[0] - b[0]) })
	out := cls[:0]
	for _, p := range ps {
		if n := len(out); n > 0 && p[0] <= out[n-1]+1 {
			if p[1] > out[n-1] {
				out[n-1] = p[1]
			}
			continue
		}
		out = append(out, p[0], p[1])
	}
	return out
}

func complementPairs(cls []rune) []rune {
	var out []rune
	next := rune(0)
	for i := 0; i < len(cls); i += 2 {
		if cls[i] > next {
			out = append(out, next, cls[i]-1)
		}
		next = cls[i+1] + 1
	}
	if next <= unicode.MaxRune {
		out = append(out, next, unicode.MaxRune)
	}
	return out
}

func classSyntax(cls []rune) string {
	if len(cls) == 0 {
		return `[^\x{0}-\x{10FFFF}]` // matches nothing
	}
	return "[" + pairsSyntax(cls) + "]"
}

func pairsSyntax(cls []rune) string {
	var b strings.Builder
	for i := 0; i < len(cls); i += 2 {
		b.WriteString(rangeSyntax([2]rune{cls[i], cls[i+1]}))
	}
	return b.String()
}

// foldLiteral spells a literal as itself if it has one case, else as the
// class of its cases.
func foldLiteral(r rune, ascii bool) string {
	cs := pyAllCases(r, ascii)
	if len(cs) == 1 {
		return regexp.QuoteMeta(string(r))
	}
	var b strings.Builder
	b.WriteByte('[')
	for _, c := range cs {
		fmt.Fprintf(&b, `\x{%X}`, c)
	}
	b.WriteByte(']')
	return b.String()
}
