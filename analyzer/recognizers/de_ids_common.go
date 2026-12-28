package recognizers

import (
	"context"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// Shared plumbing for the German ID recognizers (Presidio parity).
//
// Gating: a passed checksum from an authoritative spec emits without context;
// a format-only finding needs a context word within deIDsContextWindow bytes.
// Scores are picked so pinned overlaps are decided by score, not tie-break:
// validated 1.0 beats the generic ID (0.75-0.90); context 0.9 beats 0.85;
// soft 0.6 (unsourced checksum failed) is lifted by the context boost to 0.95.
const (
	deIDsScoreValidated = 1.0
	deIDsScoreContext   = 0.9
	deIDsScoreSoft      = 0.6

	// deIDsContextWindow is the byte window on each side of a span searched
	// for a context word; under the engine's 80-char boost window.
	deIDsContextWindow = 64
)

// deIDsContext is the context vocabulary of one identifier. Words match whole;
// stems match anywhere, for German compounds ("Personalausweisnummer" contains
// "ausweis"). Keep stems long, since a short one matches inside unrelated words.
type deIDsContext struct {
	words []string
	stems []string
	// except holds phrases around a keyword that do not count ("pass auf").
	except []string
}

// all returns every keyword, for analyzer.ContextProvider.
func (c deIDsContext) all() []string {
	out := make([]string, 0, len(c.words)+len(c.stems))
	out = append(out, c.words...)
	return append(out, c.stems...)
}

// deIDsLower lower-cases ASCII letters and Ä/Ö/Ü without changing any byte
// offset, so positions in the result index the original text.
func deIDsLower(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b[i] = c + ('a' - 'A')
		case c == 0xC3 && i+1 < len(b):
			switch b[i+1] {
			case 0x84, 0x96, 0x9C:
				b[i+1] += 0x20
			}
			i++
		}
	}
	return string(b)
}

// deIDsNoRank is the rank of a span with no context word nearby.
const deIDsNoRank = -1

// deIDsKeywordRank ranks the nearest context word to text[s:e]; lower is
// closer, deIDsNoRank means none. A word after the span ranks behind every
// word before it, since a label precedes its value ("Ausweisnummer: X,
// Passnummer: Y" gives X to the ID card). lower is deIDsLower(text).
func deIDsKeywordRank(lower string, s, e int, c deIDsContext) int {
	lo := s - deIDsContextWindow
	if lo < 0 {
		lo = 0
	}
	hi := e + deIDsContextWindow
	if hi > len(lower) {
		hi = len(lower)
	}
	best := deIDsNoRank
	consider := func(a, b int) {
		var r int
		switch {
		case b <= s:
			r = s - b
		case a >= e:
			r = deIDsContextWindow + 1 + (a - e)
		default:
			return // overlaps the span itself
		}
		if best == deIDsNoRank || r < best {
			best = r
		}
	}
	scan := func(kw string, whole bool) {
		if kw == "" {
			return
		}
		for from := lo; from < hi; {
			i := strings.Index(lower[from:hi], kw)
			if i < 0 {
				return
			}
			a := from + i
			b := a + len(kw)
			from = a + 1
			if whole && (!deIDsWordEdge(lower, a-1) || !deIDsWordEdge(lower, b)) {
				continue
			}
			if deIDsExcepted(lower, a, kw, c.except) {
				continue
			}
			consider(a, b)
		}
	}
	for _, w := range c.words {
		scan(w, true)
	}
	for _, st := range c.stems {
		scan(st, false)
	}
	return best
}

// deIDsExcepted reports whether keyword kw at a of lower is part of one of the
// except phrases.
func deIDsExcepted(lower string, a int, kw string, except []string) bool {
	for _, ex := range except {
		k := strings.Index(ex, kw)
		if k >= 0 && a-k >= 0 && strings.HasPrefix(lower[a-k:], ex) {
			return true
		}
	}
	return false
}

// deIDsWordEdge reports whether position i of lower is outside the text or
// holds a byte that is not an ASCII letter or digit.
func deIDsWordEdge(lower string, i int) bool {
	if i < 0 || i >= len(lower) {
		return true
	}
	c := lower[i]
	return !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'))
}

// deIDsHasContext reports whether a context word of c is near text[s:e].
func deIDsHasContext(lower string, s, e int, c deIDsContext) bool {
	return deIDsKeywordRank(lower, s, e, c) != deIDsNoRank
}

// deIDsIsolated reports whether text[s:e] is a token of its own: no letter or
// digit touches it, no joiner (see deIDsJoins) links it to a longer value, and
// it is not inside a URL (urls, from deIDsURLs(text)). Such a token belongs to
// a URL, email, case number or amount that other recognizers cover whole.
func deIDsIsolated(text string, urls deIDsURLIndex, s, e int) bool {
	if urls.contains(s) {
		return false
	}
	if s > 0 {
		r, n := utf8.DecodeLastRuneInString(text[:s])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
		if s-n > 0 {
			beyond, _ := utf8.DecodeLastRuneInString(text[:s-n])
			if deIDsJoins(r, beyond) {
				return false
			}
		}
	}
	if e < len(text) {
		r, n := utf8.DecodeRuneInString(text[e:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
		if e+n < len(text) {
			beyond, _ := utf8.DecodeRuneInString(text[e+n:])
			if deIDsJoins(r, beyond) {
				return false
			}
		}
	}
	return true
}

// deIDsURLIndex holds the sorted, disjoint byte ranges of URLs: from each
// "://" or "www." (URLRecognizer's anchors, url.go) to the next whitespace.
type deIDsURLIndex [][2]int

// deIDsURLs indexes the URLs of text, so an identifier in a query value or
// fragment ("?kvnr=…&…"), which no joiner links, stays inside the URL finding.
func deIDsURLs(text string) deIDsURLIndex {
	var marks []int
	for i := 0; ; {
		j := strings.Index(text[i:], "://")
		if j < 0 {
			break
		}
		marks = append(marks, i+j)
		i += j + 3
	}
	for i := 0; ; {
		j := strings.IndexByte(text[i:], '.')
		if j < 0 {
			break
		}
		if k := i + j; k >= 3 && strings.EqualFold(text[k-3:k], "www") {
			marks = append(marks, k-3)
		}
		i += j + 1
	}
	if len(marks) == 0 {
		return nil
	}
	sort.Ints(marks)
	var out deIDsURLIndex
	for _, m := range marks {
		if len(out) > 0 && m < out[len(out)-1][1] {
			continue // same URL as the previous mark
		}
		end := m
		for end < len(text) {
			r, n := utf8.DecodeRuneInString(text[end:])
			if unicode.IsSpace(r) {
				break
			}
			end += n
		}
		out = append(out, [2]int{m, end})
	}
	return out
}

// contains reports whether s lies inside a URL, after its start.
func (u deIDsURLIndex) contains(s int) bool {
	i := sort.Search(len(u), func(i int) bool { return u[i][1] > s })
	return i < len(u) && u[i][0] < s
}

// deIDsJoins reports whether separator sep links the token to beyond.
func deIDsJoins(sep, beyond rune) bool {
	switch sep {
	case '-', '–', '/', '\\', '@', '+':
		return unicode.IsLetter(beyond) || unicode.IsDigit(beyond)
	case '.', ',':
		return unicode.IsDigit(beyond)
	}
	return false
}

// deIDsSpaceBefore returns i moved back over spaces and tabs, the white space
// PhoneRecognizer accepts in a number.
func deIDsSpaceBefore(text string, i int) int {
	for i > 0 && (text[i-1] == ' ' || text[i-1] == '\t') {
		i--
	}
	return i
}

// deIDsAfterDigitGroup reports whether text[:s] ends in one to five digits
// plus spaces or tabs: a phone area code ("030 123456601"), so a bare-digit
// identifier there is probably the subscriber part. A group at the start of a
// line that does not start with 0 is a row counter, not an area code.
func deIDsAfterDigitGroup(text string, s int) bool {
	end := deIDsSpaceBefore(text, s)
	if end == s {
		return false
	}
	j := end
	for j > 0 && isASCIIDigit(text[j-1]) {
		j--
	}
	if end-j < 1 || end-j > 5 {
		return false
	}
	if text[j] != '0' {
		k := deIDsSpaceBefore(text, j)
		if k == 0 || text[k-1] == '\n' || text[k-1] == '\r' {
			return false
		}
	}
	return true
}

// deIDsAfterDigitParens reports whether text[:i] ends in parentheses holding
// digits, "+" and spaces only, as around an area code ("(040)", "(+49)").
func deIDsAfterDigitParens(text string, i int) bool {
	if i == 0 || text[i-1] != ')' {
		return false
	}
	digits := 0
	for j := i - 2; j >= 0; j-- {
		switch c := text[j]; {
		case c == '(':
			return digits > 0
		case isASCIIDigit(c):
			digits++
		case c != '+' && c != ' ':
			return false
		}
	}
	return false
}

// deIDsAfterPhonePrefix reports whether text[:s] ends like the start of a
// phone number: an area-code digit group (deIDsAfterDigitGroup), or digit
// parentheses or "+" before spaces or tabs ("(040) 381234567", "+49 (40) …").
func deIDsAfterPhonePrefix(text string, s int) bool {
	if deIDsAfterDigitGroup(text, s) {
		return true
	}
	i := deIDsSpaceBefore(text, s)
	return deIDsAfterDigitParens(text, i) || (i > 0 && text[i-1] == '+')
}

// deIDsHasLetter / deIDsHasDigit report whether s holds an ASCII letter / digit.
func deIDsHasLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func deIDsHasDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if isASCIIDigit(s[i]) {
			return true
		}
	}
	return false
}

// deIDsTokens returns the maximal runs of upper-case ASCII letters and digits
// of length [minLen, maxLen]. A byte loop, because a regexp costs several
// times more on long texts.
func deIDsTokens(text string, minLen, maxLen int) [][2]int {
	var out [][2]int
	for i := 0; i < len(text); {
		c := text[i]
		if !isASCIIDigit(c) && (c < 'A' || c > 'Z') {
			i++
			continue
		}
		j := i + 1
		for j < len(text) && (isASCIIDigit(text[j]) || (text[j] >= 'A' && text[j] <= 'Z')) {
			j++
		}
		if n := j - i; n >= minLen && n <= maxLen {
			out = append(out, [2]int{i, j})
		}
		i = j
	}
	return out
}

// deIDsSpan is one finding before it becomes an analyzer.RecognizerResult.
type deIDsSpan struct {
	start, end int
	score      float64
}

// deIDsQuery carries the request parameters a finder may need.
type deIDsQuery struct {
	language string   // request language ("de", "en", ...)
	entities []string // requested entity types; empty means all
}

// requests reports whether entity type t is among the requested ones (all
// are, when none is named).
func (q deIDsQuery) requests(t string) bool {
	if len(q.entities) == 0 {
		return true
	}
	for _, e := range q.entities {
		if strings.EqualFold(e, t) {
			return true
		}
	}
	return false
}

// deIDsRecognizer is the EntityRecognizer behind every German ID constructor.
// findQ, when set, replaces find and also gets the request parameters.
type deIDsRecognizer struct {
	name   string
	entity string
	ctx    deIDsContext
	find   func(text string) []deIDsSpan
	findQ  func(text string, q deIDsQuery) []deIDsSpan
}

func (r *deIDsRecognizer) Name() string                 { return r.name }
func (r *deIDsRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *deIDsRecognizer) SupportedLanguages() []string { return []string{"*"} }

// ContextKeywords implements analyzer.ContextProvider.
func (r *deIDsRecognizer) ContextKeywords() map[string][]string {
	return map[string][]string{r.entity: r.ctx.all()}
}

func (r *deIDsRecognizer) Analyze(_ context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	var spans []deIDsSpan
	if r.findQ != nil {
		spans = r.findQ(text, deIDsQuery{language: language, entities: entities})
	} else {
		spans = r.find(text)
	}
	if len(spans) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(spans))
	for _, sp := range spans {
		out = append(out, analyzer.RecognizerResult{
			Start:          sp.start,
			End:            sp.end,
			Score:          sp.score,
			EntityType:     r.entity,
			RecognizerName: r.name,
		})
	}
	return out, nil
}
