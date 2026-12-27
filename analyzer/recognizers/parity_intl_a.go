package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityIntlA returns the CA, ES, IN, SE, TH and TR recognizers added for
// Presidio parity. anonde.go's patternRecognizers() appends them, so every
// engine constructor picks them up.
//
// Gating policy:
//
//   - Context-free only when format and checksum come from a reachable
//     issuing-authority source and the checksum is strong: the
//     separator-written Swedish personnummer under language "sv", and a
//     Canadian postal code right after a province symbol.
//   - Every other surface needs a keyword nearby: format-only ones (CA postal
//     code, TR plate, ES passport), weak checksums (CA SIN, SE
//     organisationsnummer: Luhn passes 1 in 10) and unpublished algorithms
//     (TR national ID, TH TNIN, IN GSTIN).
//
// All run for every language ("*"); the gate keeps them precise.
func ParityIntlA() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewCASINRecognizer(),
		NewCAPostalCodeRecognizer(),
		NewSEPersonnummerRecognizer(),
		NewSEOrganisationsnummerRecognizer(),
		NewTRNationalIDRecognizer(),
		NewTRLicensePlateRecognizer(),
		NewTHTNINRecognizer(),
		NewESPassportRecognizer(),
		NewINGSTINRecognizer(),
	}
}

// intlaContextWindow is how many runes either side of a match the context
// gate scans for a keyword. Runes, not bytes, so Thai (3 bytes per rune) and
// Turkish keywords get the same reach as ASCII ones.
const intlaContextWindow = 64

// intlaWordTail caps, in bytes, how far hasContextNear widens a window edge
// to finish an ASCII word the window cut in half.
const intlaWordTail = 32

// intlaPattern is one surface of an intlaRecognizer.
type intlaPattern struct {
	re *regexp.Regexp
	// score is the final score of a validated match without context nearby.
	// Zero means the surface needs a context keyword nearby (gated).
	score float64
	// freeIn, when set, limits the context-free score to these request
	// languages; under any other language the surface is gated.
	freeIn []string
	// contextScore is the final score of a validated match with a context
	// keyword nearby.
	contextScore float64
	// require, when set, drops a match unless it returns true: a check on the
	// surroundings that is clearer in code than in the regex.
	require func(text string, start, end int, language string) bool
}

// intlaRecognizer is the shape of the ParityIntlA recognizers. Unlike
// validatedRecognizer (regional.go):
//
//   - the context gate is per surface, so a separator-written form can run
//     context-free while the bare digit run stays gated;
//   - keywords are case-insensitive word prefixes and acronyms case-sensitive
//     whole words, so "SIN" opens the gate but the Spanish "sin" does not;
//   - it does NOT implement analyzer.ContextProvider, so scores are final. The
//     exception is the shared POSTAL_CODE type, which other recognizers'
//     keywords (USZipRecognizer's "zip") boost by up to 0.35.
type intlaRecognizer struct {
	name     string
	entity   string
	patterns []intlaPattern
	// keywords are lower-case phrases matched case-insensitively as word
	// prefixes. acronyms are matched case-sensitively as whole words.
	keywords []string
	acronyms []string
	// normalize prepares the matched text for validate. Optional.
	normalize func(string) string
	// validate rejects a match whose checksum or structure fails. Optional.
	validate func(string) bool
}

func (r *intlaRecognizer) Name() string                 { return r.name }
func (r *intlaRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *intlaRecognizer) SupportedLanguages() []string { return []string{"*"} }

// Analyze implements analyzer.EntityRecognizer.
func (r *intlaRecognizer) Analyze(_ context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	type span struct{ s, e int }
	best := map[span]float64{}
	var order []span
	// Drop matches inside a URL so the wider URL finding stands, unless the
	// request excludes URL: then the ID is the only redaction left.
	yieldURL := intlaWants(entities, "URL")
	var urls [][]int
	urlsDone := false
	// Skip the regex scan of gated surfaces when no keyword occurs anywhere
	// in the text; the scan is the expensive part.
	keywordChecked, keywordAnywhere := false, false
	for _, p := range r.patterns {
		free := p.score > 0 && (len(p.freeIn) == 0 || intlaContains(p.freeIn, language))
		if !free {
			if !keywordChecked {
				keywordAnywhere, keywordChecked = r.anyKeywordIn(text), true
			}
			if !keywordAnywhere {
				continue
			}
		}
		for _, m := range p.re.FindAllStringIndex(text, -1) {
			s, e := m[0], m[1]
			if !intlaIsolated(text, s, e) {
				continue
			}
			if yieldURL {
				if !urlsDone {
					urls, urlsDone = intlaURLSpans(text), true
				}
				if intlaOverlapsAny(urls, s, e) {
					continue
				}
			}
			if p.require != nil && !p.require(text, s, e, language) {
				continue
			}
			candidate := text[s:e]
			if r.normalize != nil {
				candidate = r.normalize(candidate)
			}
			if r.validate != nil && !r.validate(candidate) {
				continue
			}
			score := p.contextScore
			if !r.hasContextNear(text, s, e) {
				if !free {
					continue
				}
				score = p.score
			}
			if score > intlaYieldScore && intlaAfterDialPrefix(text, s) {
				// Behind "+46 " or "0046 " the digits are a phone number's
				// tail: score below phone recognizers so their span wins, but
				// still redact when no phone finding exists.
				score = intlaYieldScore
			}
			key := span{s, e}
			cur, seen := best[key]
			if !seen {
				order = append(order, key)
			}
			if !seen || score > cur {
				best[key] = score
			}
		}
	}
	if len(order) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(order))
	for _, sp := range order {
		out = append(out, analyzer.RecognizerResult{
			Start:          sp.s,
			End:            sp.e,
			Score:          best[sp],
			EntityType:     r.entity,
			RecognizerName: r.name,
		})
	}
	return out, nil
}

// anyKeywordIn reports whether any keyword or acronym occurs anywhere in text.
// It is a superset of hasContextNear's windows, so false proves no gated match
// can pass.
func (r *intlaRecognizer) anyKeywordIn(text string) bool {
	for _, ac := range r.acronyms {
		if strings.Contains(text, ac) {
			return true
		}
	}
	if len(r.keywords) == 0 {
		return false
	}
	lower := strings.ToLower(text)
	for _, kw := range r.keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// hasContextNear reports whether a keyword or acronym sits within
// intlaContextWindow runes of [s,e). The match itself is excluded so an ID
// can never confirm itself.
func (r *intlaRecognizer) hasContextNear(text string, s, e int) bool {
	// A window edge that cuts an ASCII word would fake the word boundary
	// keywords need ("caractéristiques" cut to "aractéristiques" reads as
	// "arac"). Widen the edge to the word's end (at most intlaWordTail
	// bytes), or drop the fragment if the word is longer.
	lo := intlaBackRunes(text, s, intlaContextWindow)
	for n := 0; lo > 0 && intlaIsWordByte(text[lo-1]); n++ {
		if n == intlaWordTail {
			for lo < s && intlaIsWordByte(text[lo]) {
				lo++
			}
			break
		}
		lo--
	}
	hi := intlaForwardRunes(text, e, intlaContextWindow)
	for n := 0; hi < len(text) && intlaIsWordByte(text[hi]) && n < intlaWordTail; n++ {
		hi++
	}
	before, after := text[lo:s], text[e:hi]
	for _, side := range [2]string{before, after} {
		if side == "" {
			continue
		}
		lower := strings.ToLower(side)
		for _, kw := range r.keywords {
			if intlaHasWordPrefix(lower, kw) {
				return true
			}
		}
		for _, ac := range r.acronyms {
			if intlaHasWord(side, ac) {
				return true
			}
		}
	}
	return false
}

// intlaBackRunes returns the byte offset n runes before i (or 0).
func intlaBackRunes(text string, i, n int) int {
	for ; n > 0 && i > 0; n-- {
		_, size := utf8.DecodeLastRuneInString(text[:i])
		i -= size
	}
	return i
}

// intlaForwardRunes returns the byte offset n runes after i (or len(text)).
func intlaForwardRunes(text string, i, n int) int {
	for ; n > 0 && i < len(text); n-- {
		_, size := utf8.DecodeRuneInString(text[i:])
		i += size
	}
	return i
}

// intlaIsWordByte reports whether b is an ASCII letter or digit.
func intlaIsWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// intlaHasWordPrefix reports whether needle occurs in hay with a word boundary
// on its left only, so keywords also match inflected and plural forms.
func intlaHasWordPrefix(hay, needle string) bool {
	for i := 0; i+len(needle) <= len(hay); {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		start := i + j
		if start == 0 || !intlaIsWordByte(hay[start-1]) {
			return true
		}
		i = start + 1
	}
	return false
}

// intlaHasWord reports whether needle occurs in hay as a whole word,
// case-sensitively.
func intlaHasWord(hay, needle string) bool {
	for i := 0; i+len(needle) <= len(hay); {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(needle)
		if (start == 0 || !intlaIsWordByte(hay[start-1])) && (end == len(hay) || !intlaIsWordByte(hay[end])) {
			return true
		}
		i = start + 1
	}
	return false
}

// intlaIsolated rejects a span that is a fragment of a longer token:
//
//   - an ASCII letter, digit, underscore or "@" touching either edge;
//   - a separator joining it to more digits ("123-456-789-0") or a hyphen
//     joining it to a word in front ("INV-231205-0004");
//   - a space-grouped, letter-free match next to another digit group.
//
// Otherwise a fixed-length regex matches inside longer tokens, and a fragment
// that outscores the wider finding would shrink the redaction.
func intlaIsolated(text string, s, e int) bool {
	if s > 0 {
		b := text[s-1]
		if intlaIsWordByte(b) || b == '_' || b == '@' {
			return false
		}
		if intlaIsJoiner(b) && s > 1 && intlaIsDigit(text[s-2]) {
			return false
		}
		if b == '-' && s > 1 && intlaIsWordByte(text[s-2]) {
			return false
		}
	}
	if e < len(text) {
		b := text[e]
		if intlaIsWordByte(b) || b == '_' || b == '@' {
			return false
		}
		if intlaIsJoiner(b) && e+1 < len(text) && intlaIsDigit(text[e+1]) {
			return false
		}
	}
	if intlaDigitGroups(text[s:e]) {
		if s > 1 && text[s-1] == ' ' && intlaIsDigit(text[s-2]) {
			return false
		}
		if e+1 < len(text) && text[e] == ' ' && intlaIsDigit(text[e+1]) {
			return false
		}
	}
	return true
}

// intlaDigitGroups reports whether m is digit groups separated by spaces
// (and possibly hyphens), with no letters.
func intlaDigitGroups(m string) bool {
	if !strings.Contains(m, " ") {
		return false
	}
	for i := 0; i < len(m); i++ {
		if c := m[i]; !intlaIsDigit(c) && c != ' ' && c != '-' {
			return false
		}
	}
	return true
}

// intlaURLSpans returns the spans URLRecognizer reports (its urlRE), so a
// match is dropped exactly where the URL finding exists.
func intlaURLSpans(text string) [][]int {
	if !strings.Contains(text, "://") && !intlaHasFoldWWW(text) {
		return nil
	}
	return urlRE.FindAllStringIndex(text, -1)
}

// intlaHasFoldWWW reports whether text contains "www." in any case.
func intlaHasFoldWWW(text string) bool {
	for i := 0; i+4 <= len(text); i++ {
		if text[i+3] == '.' && text[i]|0x20 == 'w' && text[i+1]|0x20 == 'w' && text[i+2]|0x20 == 'w' {
			return true
		}
	}
	return false
}

// intlaOverlapsAny reports whether [s,e) overlaps a span in spans, which
// are sorted and disjoint (FindAllStringIndex output).
func intlaOverlapsAny(spans [][]int, s, e int) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > s })
	return i < len(spans) && spans[i][0] < e
}

// intlaWants reports whether a request for entities includes entity (an
// empty request means every entity).
func intlaWants(entities []string, entity string) bool {
	return len(entities) == 0 || intlaContains(entities, entity)
}

func intlaContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// intlaYieldScore is the score of a match behind a dialling prefix: below
// every phone recognizer (0.75-0.85), above the 0.3 server threshold.
const intlaYieldScore = 0.5

// intlaAfterDialPrefix reports whether text[:s] ends in an international
// dialling prefix and an optional space or hyphen: "+" and a one- to
// three-digit country code ("+46 ", "+1-", "+66"), or "00" and the code as
// a token of its own ("0046 ", "0090-").
func intlaAfterDialPrefix(text string, s int) bool {
	i := s
	if i > 0 && (text[i-1] == ' ' || text[i-1] == '-') {
		i--
	}
	n := 0
	for i > 0 && n < 6 && intlaIsDigit(text[i-1]) {
		i--
		n++
	}
	if n >= 1 && n <= 3 && i > 0 && text[i-1] == '+' {
		return true
	}
	return n >= 3 && n <= 5 && text[i] == '0' && text[i+1] == '0' &&
		(i == 0 || (!intlaIsWordByte(text[i-1]) && text[i-1] != '+'))
}

func intlaIsJoiner(b byte) bool { return b == '-' || b == '.' || b == '/' || b == '+' }

func intlaIsDigit(b byte) bool { return b >= '0' && b <= '9' }

// intlaDigits strips everything but ASCII digits.
func intlaDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if intlaIsDigit(s[i]) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// intlaAlnumUpper strips everything but ASCII letters and digits and
// upper-cases the letters.
func intlaAlnumUpper(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteByte(c - 'a' + 'A')
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteByte(c)
		}
	}
	return b.String()
}
