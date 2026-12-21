package recognizers

import (
	"context"
	"regexp"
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
// Scores, chosen so that the winner of every overlap the tests pin is
// deterministic (SortResults is unstable, so exact ties of span, score and
// length must never decide a type):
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
// not inside a URL. A joiner is "-", "/", "\", "@" or "+" before or after a
// letter or digit, or "." or "," before or after a digit. Such a token is part
// of a URL, an email address, a hyphenated case number or an amount, which
// other recognizers cover whole; emitting the inner part at a higher score
// would make the conflict resolver drop the whole and leave the rest visible.
func deIDsIsolated(text string, s, e int) bool {
	if deIDsInURL(text, s) {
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

// deIDsURLScan bounds how far deIDsInURL looks back for a URL scheme.
const deIDsURLScan = 2048

// deIDsInURL reports whether position s sits inside a URL: the run of
// non-space characters that ends at s contains "://" or "www.", the two
// starts URLRecognizer anchors on (url.go). A query value or fragment
// ("?kvnr=…&…", "#…") is not linked by a joiner, so this is the check that
// keeps an identifier there from evicting the URL finding.
func deIDsInURL(text string, s int) bool {
	lo := s
	for lo > 0 && s-lo < deIDsURLScan {
		r, n := utf8.DecodeLastRuneInString(text[:lo])
		if unicode.IsSpace(r) {
			break
		}
		lo -= n
	}
	run := text[lo:s]
	if len(run) < 4 {
		return false
	}
	return strings.Contains(run, "://") || strings.Contains(strings.ToLower(run), "www.")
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

// deIDsTokenRE matches maximal runs of upper-case ASCII letters and digits:
// the surface of every letter-and-digit identifier this lane handles.
var deIDsTokenRE = regexp.MustCompile(`[0-9A-Z]+`)

// deIDsSpan is one finding before it becomes an analyzer.RecognizerResult.
type deIDsSpan struct {
	start, end int
	score      float64
}

// deIDsRecognizer is the EntityRecognizer behind every lane-L5 constructor.
// find returns the spans for one text; findLang, when set, is used instead
// and also gets the request language. The recognizer adds the entity type
// and its own name.
type deIDsRecognizer struct {
	name     string
	entity   string
	ctx      deIDsContext
	find     func(text string) []deIDsSpan
	findLang func(text, language string) []deIDsSpan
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
func (r *deIDsRecognizer) Analyze(_ context.Context, text string, _ []string, language string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	var spans []deIDsSpan
	if r.findLang != nil {
		spans = r.findLang(text, language)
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
