package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityIntlA returns the CA, ES, IN, SE, TH and TR recognizers added for
// Presidio parity.
//
// Gating: context-free only with a sourced format and strong checksum (the
// "sv" separator personnummer, a postal code after a province symbol). Every
// other surface needs a nearby keyword. All run for every language.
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
	// within, when set, returns a wider finding of another entity that
	// contains the match, as another recognizer reports it (see Analyze).
	within func(text string, start, end int, language string) (ws, we int, entity string, ok bool)
}

// intlaRecognizer is the shape of the ParityIntlA recognizers. Unlike
// validatedRecognizer (regional.go):
//
//   - the context gate is per surface;
//   - keywords are case-insensitive prefixes, acronyms case-sensitive words;
//   - it is not an analyzer.ContextProvider, so scores are final (except the
//     shared POSTAL_CODE type, boosted by other recognizers' keywords).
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

	keyOnce sync.Once
	keyForm []string // keywords in intlaKeyText form
}

func (r *intlaRecognizer) Name() string                 { return r.name }
func (r *intlaRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *intlaRecognizer) SupportedLanguages() []string { return []string{"*"} }

// Analyze implements analyzer.EntityRecognizer.
//
// A match inside a wider finding of another entity (a URL, or for a plate an
// Indian registration) is reported as that wider finding at the match's own
// score, so the whole span survives any threshold the match would survive and
// a narrower match never evicts it. When the request excludes that entity, the
// match is reported alone.
func (r *intlaRecognizer) Analyze(_ context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	type span struct {
		s, e   int
		entity string
	}
	best := map[span]float64{}
	var order []span
	wantURL := intlaWants(entities, "URL")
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
			// "INV-231205-0004" is one token; "GSTIN-27ABCPK1234F1Z5" is a
			// label and its value.
			if s > 1 && text[s-1] == '-' && intlaIsWordByte(text[s-2]) && !r.isLabel(text, s-1) {
				continue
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
			key := span{s, e, r.entity}
			if wantURL {
				if !urlsDone {
					urls, urlsDone = intlaURLSpans(text), true
				}
				if u := intlaOverlapping(urls, s, e); u != nil {
					key = span{min(s, u[0]), max(e, u[1]), "URL"}
				}
			}
			if key.entity == r.entity && p.within != nil {
				if ws, we, entity, ok := p.within(text, s, e, language); ok && intlaWants(entities, entity) {
					key = span{min(s, ws), max(e, we), entity}
				}
			}
			if key.entity == r.entity {
				// "+46 " or "0046 " before the digits: cover the prefix too,
				// so the ID never leaves a phone number's country code bare.
				if ps := intlaDialPrefixStart(text, s); ps >= 0 {
					key.s = ps
				}
			}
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
			EntityType:     sp.entity,
			RecognizerName: r.name,
		})
	}
	return out, nil
}

// keywordForms returns the keywords in intlaKeyText form.
func (r *intlaRecognizer) keywordForms() []string {
	r.keyOnce.Do(func() {
		r.keyForm = make([]string, len(r.keywords))
		for i, kw := range r.keywords {
			r.keyForm[i] = intlaKeyText(kw)
		}
	})
	return r.keyForm
}

// isLabel reports whether the word that ends at text[end] is one of the
// recognizer's acronyms or starts with one of its keywords.
func (r *intlaRecognizer) isLabel(text string, end int) bool {
	start := end
	for start > 0 && (intlaIsWordByte(text[start-1]) || text[start-1] == '.') {
		start--
	}
	word := text[start:end]
	if intlaContains(r.acronyms, word) {
		return true
	}
	key := intlaKeyText(word)
	for _, kw := range r.keywordForms() {
		if strings.HasPrefix(key, kw) {
			return true
		}
	}
	return false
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
	key := intlaKeyText(text)
	for _, kw := range r.keywordForms() {
		if strings.Contains(key, kw) {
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
		key := intlaKeyText(side)
		for _, kw := range r.keywordForms() {
			if intlaHasWordPrefix(key, kw) {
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

// intlaKeyText puts s in the form keywords are matched in: lower case, the
// Turkish dotless ı as i (upper-case "VATANDAŞLIK" lowers to "vatandaşlik"),
// '_' and '-' as spaces, and a space at a camelCase boundary, so the JSON keys
// "postal_code" and "postalCode" read as "postal code".
func intlaKeyText(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	prevLower := false
	for _, c := range s {
		switch {
		case c == '_' || c == '-':
			b.WriteByte(' ')
			prevLower = false
			continue
		case c == 'ı':
			c = 'i'
		case c >= 'A' && c <= 'Z' && prevLower:
			b.WriteByte(' ')
		}
		prevLower = c >= 'a' && c <= 'z'
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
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

// intlaIsolated rejects a span that is a fragment of a longer token (word byte,
// "@", or a separator joining it to more digits), so a fragment cannot
// outscore the wider finding and shrink the redaction. A hyphen joining it to
// a word is checked in Analyze, which knows the recognizer's labels.
func intlaIsolated(text string, s, e int) bool {
	if s > 0 {
		b := text[s-1]
		if intlaIsWordByte(b) || b == '_' || b == '@' {
			return false
		}
		if intlaIsJoiner(b) && s > 1 && intlaIsDigit(text[s-2]) {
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

// intlaOverlapping returns the first span in spans that overlaps [s,e), or
// nil. spans are sorted and disjoint (FindAllStringIndex output).
func intlaOverlapping(spans [][]int, s, e int) []int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i][1] > s })
	if i < len(spans) && spans[i][0] < e {
		return spans[i]
	}
	return nil
}

// intlaWants reports whether a request for entities includes entity (an
// empty request means every entity). Case-insensitive, as the engine's
// recognizer selection.
func intlaWants(entities []string, entity string) bool {
	if len(entities) == 0 {
		return true
	}
	for _, x := range entities {
		if strings.EqualFold(x, entity) {
			return true
		}
	}
	return false
}

func intlaContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// intlaDialPrefixStart returns where an international dialling prefix that
// text[:s] ends in starts, or -1. The prefix is "+" and a one- to three-digit
// country code ("+46 ", "+1-", "+66"), or "00" and the code as a token of its
// own ("0046 ", "0090-"), then an optional space or hyphen.
func intlaDialPrefixStart(text string, s int) int {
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
		return i - 1
	}
	if n >= 3 && n <= 5 && text[i] == '0' && text[i+1] == '0' &&
		(i == 0 || (!intlaIsWordByte(text[i-1]) && text[i-1] != '+')) {
		return i
	}
	return -1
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
