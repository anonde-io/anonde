package recognizers

import (
	"sort"
	"strings"
)

// An ID inside a URL or e-mail address is reported on its own span, whatever
// the request. The resolver (analyzer.RemoveConflicts) lets it win over the URL
// or EMAIL_ADDRESS finding at any score when its recognizer drops a candidate
// failing its checksum, and otherwise by score; the rest of the link stays
// that type.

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

// linkSpans holds the spans URLRecognizer and EmailRecognizer report in one
// text, found on first use. A recognizer that reads '/' or '@' as joining a
// token to a longer one asks it whether the token is inside a link, where they
// separate a path segment or a local part instead.
type linkSpans struct {
	text  string
	done  bool
	spans [][2]int // sorted by start
	reach []int    // largest end among spans[:i+1]
}

// contains reports whether one URL or e-mail address covers [s,e).
func (l *linkSpans) contains(s, e int) bool {
	if !l.done {
		l.find()
	}
	i := sort.Search(len(l.spans), func(i int) bool { return l.spans[i][0] > s })
	return i > 0 && l.reach[i-1] >= e
}

func (l *linkSpans) find() {
	l.done = true
	for _, m := range urlSpans(l.text) {
		l.spans = append(l.spans, [2]int{m[0], m[1]})
	}
	l.spans = append(l.spans, emailSpans(l.text)...)
	sort.Slice(l.spans, func(i, j int) bool { return l.spans[i][0] < l.spans[j][0] })
	l.reach = make([]int, len(l.spans))
	for i, sp := range l.spans {
		l.reach[i] = sp[1]
		if i > 0 {
			l.reach[i] = max(l.reach[i], l.reach[i-1])
		}
	}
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
