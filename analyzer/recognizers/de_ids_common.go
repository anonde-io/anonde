package recognizers

import (
	"context"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// Shared plumbing for the German identifier recognizers (Presidio-parity lane
// L5): Personalausweis, Reisepass, Rentenversicherungsnummer, KVNR, USt-IdNr.,
// LANR, BSNR, Steuernummer, KFZ-Kennzeichen, Handelsregister, Führerschein.
//
// Gating policy (plan §2.3, founder decision D5):
//
//   - A finding whose checksum comes from an authoritative spec and passes is
//     emitted everywhere, for every language, without a context word.
//   - A format-only finding (no checksum, or one this file cannot source) is
//     emitted only when one of its context words sits within
//     deIDsContextWindow bytes of the span.
//
// Scores, chosen so that the winner of every overlap the tests pin is decided
// by score (an exact tie of span, score and length falls to SortResults'
// tie-break on entity type and recognizer name, which says nothing about
// which type is right):
//
//   - deIDsScoreValidated (1.0): checksum passed. Beats the generic ID
//     (DEClinicalIDRecognizer, 0.75-0.90) on the same value.
//   - deIDsScoreContext (0.9): format plus context word. Still beats the
//     generic ID's keyword-anchored 0.85 and an unboosted phone's 0.85, and
//     the engine's context boost (+0.35) lifts it to 1.0, where a longer span
//     sorts first on the same start.
//   - deIDsScoreSoft (0.6): context word present but a checksum this file
//     cannot source failed. The boost lifts it to 0.95, still above the
//     generic ID's 0.85.
const (
	deIDsScoreValidated = 1.0
	deIDsScoreContext   = 0.9
	deIDsScoreSoft      = 0.6

	// deIDsContextWindow is the byte window on each side of a span that is
	// searched for a context word. Smaller than the engine's 80-char boost
	// window, so a gated finding normally also gets the boost.
	deIDsContextWindow = 64
)

// deIDsContext is the context vocabulary of one identifier. Words match as
// whole words (ASCII letter/digit boundaries); stems match anywhere, which is
// what German compounds need ("Personalausweisnummer" contains "ausweis").
// Keep stems long and specific: a short stem matches inside unrelated words.
type deIDsContext struct {
	words []string
	stems []string
}

// all returns every keyword, for analyzer.ContextProvider (the engine boost
// matches them as whole words).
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
			// Ä (C3 84), Ö (C3 96), Ü (C3 9C) → ä (C3 A4), ö (C3 B6), ü (C3 BC).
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

// deIDsKeywordRank reports how close the nearest context word is to
// text[s:e]; lower is closer. A word before the span ranks by its distance; a
// word after it ranks behind every word before it, since a label precedes its
// value ("Ausweisnummer: X, Passnummer: Y" must give X to the ID card).
// lower is deIDsLower(text). Returns deIDsNoRank when no word is within
// deIDsContextWindow bytes.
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
// digit touches it, no joiner links it to more of a longer value, and it is
// not inside a URL (urls, from deIDsURLs(text)). A joiner is "-", "/", "\\",
// "@" or "+" before or after a letter or digit, or "." or "," before or after
// a digit. Such a token is part of a URL, an email address, a hyphenated case
// number or an amount, which other recognizers cover whole; emitting the
// inner part at a higher score would make the conflict resolver drop the
// whole and leave the rest visible.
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

// deIDsURLIndex holds the byte ranges of text that sit inside a URL: from
// each "://" or "www." (the two starts URLRecognizer anchors on, url.go) to
// the next whitespace. Sorted and disjoint.
type deIDsURLIndex [][2]int

// deIDsURLs indexes the URLs of text in one pass, so that an identifier in a
// query value or fragment ("?kvnr=…&…", "#…"), which no joiner links, does not
// evict the URL finding. Text without a URL costs one scan and no allocation.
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

// contains reports whether position s lies after a URL start and before the
// end of that URL.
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

// deIDsAfterDigitGroup reports whether text[:s] ends in a group of one to
// five digits plus one space or tab: the area code of a phone number, as in
// "030 123456601". A bare-digit identifier there is more likely the
// subscriber part of that number; emitting it would let it evict the phone
// finding and leave the area code visible.
func deIDsAfterDigitGroup(text string, s int) bool {
	if s < 2 || (text[s-1] != ' ' && text[s-1] != '\t') {
		return false
	}
	end := s - 1
	j := end
	for j > 0 && isASCIIDigit(text[j-1]) {
		j--
	}
	return end-j >= 1 && end-j <= 5
}

// deIDsAfterPhonePrefix reports whether text[:s] ends like the start of a
// phone number whose rest could be text[s:]: an area-code digit group
// (deIDsAfterDigitGroup), or a ")" or "+" before spaces and tabs
// ("(040) 381234567", "+49 (40) …"). A bare-digit identifier there would
// evict the phone finding and leave its prefix visible.
func deIDsAfterPhonePrefix(text string, s int) bool {
	if deIDsAfterDigitGroup(text, s) {
		return true
	}
	i := s
	for i > 0 && (text[i-1] == ' ' || text[i-1] == '\t') {
		i--
	}
	return i > 0 && (text[i-1] == ')' || text[i-1] == '+')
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

// deIDsTokens returns the maximal runs of upper-case ASCII letters and
// digits whose length is within [minLen, maxLen]: the surface of every
// letter-and-digit identifier this lane handles. A byte loop, because a
// regexp here costs several times more on long texts.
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

// deIDsRecognizer is the EntityRecognizer behind every lane-L5 constructor.
// find returns the spans for one text; findQ, when set, is used instead and
// also gets the request parameters. The recognizer adds the entity type and
// its own name.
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

// ContextKeywords implements analyzer.ContextProvider, so the engine's
// context boost raises a finding that has one of its words nearby.
func (r *deIDsRecognizer) ContextKeywords() map[string][]string {
	return map[string][]string{r.entity: r.ctx.all()}
}

// Analyze runs the recognizer's finder over text.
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
