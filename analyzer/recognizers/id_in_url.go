package recognizers

import (
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// An ID that overlaps a URL is reported over the whole URL, under the ID's own
// type and score, when the request includes URL: a URL kept in clear (Keep,
// detect-only) then never shows the ID, and an ID that outscores the URL
// finding never leaves the rest of the URL bare. A request without URL gets
// the ID alone; it is never dropped.

// entityRequested reports whether a request for entities includes entity
// (none listed means all), compared case-insensitively as the engine selects
// recognizers.
func entityRequested(entities []string, entity string) bool {
	if len(entities) == 0 {
		return true
	}
	for _, e := range entities {
		if strings.EqualFold(e, entity) {
			return true
		}
	}
	return false
}

// urlSpans returns the spans URLRecognizer reports (urlRE), sorted and
// disjoint; nil when text has no "://" or "www.".
func urlSpans(text string) [][]int {
	if !strings.Contains(text, "://") && !hasFoldWWW(text) {
		return nil
	}
	return urlRE.FindAllStringIndex(text, -1)
}

// hasFoldWWW reports whether text contains "www." in any case.
func hasFoldWWW(text string) bool {
	for i := 0; i+4 <= len(text); i++ {
		if text[i+3] == '.' && text[i]|0x20 == 'w' && text[i+1]|0x20 == 'w' && text[i+2]|0x20 == 'w' {
			return true
		}
	}
	return false
}

// widenFindings widens each of one recognizer's findings with widen and
// merges findings that end up on the same span, keeping the higher score.
// rs is reused.
func widenFindings(rs []analyzer.RecognizerResult, widen func(s, e int) (int, int)) []analyzer.RecognizerResult {
	var at map[[2]int]int // widened span -> index in out
	out := rs[:0]
	for _, r := range rs {
		s, e := widen(r.Start, r.End)
		if s != r.Start || e != r.End {
			if i, ok := at[[2]int{s, e}]; ok {
				out[i].Score = max(out[i].Score, r.Score)
				continue
			}
			if at == nil {
				at = map[[2]int]int{}
			}
			at[[2]int{s, e}] = len(out)
			r.Start, r.End = s, e
		}
		out = append(out, r)
	}
	return out
}

// widenOver extends [s,e) over every span it overlaps. spans are sorted and
// disjoint (FindAllStringIndex output). urlRE's [^\s]* runs across '","' in
// compact JSON, so a value can be partly covered.
func widenOver(spans [][]int, s, e int) (int, int) {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > s })
	for ; i < len(spans) && spans[i][0] < e; i++ {
		s, e = min(s, spans[i][0]), max(e, spans[i][1])
	}
	return s, e
}
