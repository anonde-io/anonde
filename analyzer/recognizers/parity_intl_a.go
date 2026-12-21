package recognizers

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// Owner: lane L7 (international set A) of the Presidio-parity work. Lane L7 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "intla" prefix, because
// package recognizers is shared by five lanes.

// ParityIntlA returns the recognizers lane L7 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
// Gating policy (PLAN §2.3 / §1.9), per recognizer:
//
//   - A surface runs context-free only when its format AND checksum come
//     from a reachable issuing-authority source AND the checksum is strong
//     for that surface: today only the separator-written Swedish
//     personnummer (Skatteverket SKV 704, Luhn + birth-date check). A
//     Canadian postal code right after a province symbol ("ON M5V 3L9") is
//     also accepted without a keyword: the symbol is the context.
//   - Every other surface needs a context keyword near the match (an
//     intlaPattern with score 0). That covers format-only recognizers (CA
//     postal code, TR plate, ES passport), weak checksums on bare digit runs
//     (CA SIN and SE organisationsnummer: Luhn passes 1 in 10), and
//     checksums whose algorithm no issuing authority publishes in a form we
//     could reach (TR national ID, TH TNIN, IN GSTIN). Lifting the gate on
//     the latter is a one-field change once a source is accepted.
//
// All of them run for every language ("*"): the gate, not the request
// language, is what keeps them precise.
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
	// contextScore is the final score of a validated match with a context
	// keyword nearby.
	contextScore float64
	// require, when set, keeps a match of this pattern only if it returns
	// true: a check on the match's surroundings (a structural anchor, or the
	// absence of a longer token it belongs to) that is cheaper or clearer in
	// code than in the regex. language is the request language. Optional.
	require func(text string, start, end int, language string) bool
}

// intlaRecognizer is the lane-L7 recognizer shape. It differs from
// validatedRecognizer (regional.go) in three ways this lane needs:
//
//   - the context gate is per surface, so one recognizer can run a
//     separator-written form context-free and keep the bare digit run gated;
//   - keywords come in a case-insensitive list (matched as word prefixes, so
//     inflected forms like "personnumret" or "pasaportes" count) and a
//     case-sensitive acronym list (whole words), so "SIN" and "NAS" open the
//     gate but the Spanish "sin" and Portuguese "nas" do not;
//   - it deliberately does NOT implement analyzer.ContextProvider, so this
//     lane's keywords never boost other recognizers' findings of a shared
//     type, and no L7-only entity type has keywords the engine-level boost
//     could apply: those scores are final. The one exception is the shared
//     POSTAL_CODE type (CA postal codes): other recognizers' POSTAL_CODE
//     keywords (USZipRecognizer's "zip", "address", ...) do boost it, up to
//     +0.35.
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
func (r *intlaRecognizer) Analyze(_ context.Context, text string, _ []string, language string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	type span struct{ s, e int }
	best := map[span]float64{}
	var order []span
	// Gated surfaces cannot match unless a keyword or acronym occurs
	// somewhere in the text, so check that once and skip their regex scan
	// otherwise. Most text carries none of a recognizer's keywords, and the
	// scan is the expensive part.
	keywordChecked, keywordAnywhere := false, false
	for _, p := range r.patterns {
		if p.score == 0 {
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
				if p.score == 0 {
					continue // gated surface, no keyword nearby
				}
				score = p.score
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

// anyKeywordIn reports whether any keyword or acronym occurs anywhere in
// text, ignoring word boundaries. It is a superset of hasContextNear over
// every possible window, so a false answer proves no gated match can pass.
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
	// A window edge that cuts an ASCII word in half would fake the word
	// boundary keywords need ("caractéristiques" cut to "aractéristiques"
	// reads as a word starting "arac"). Widen the edge to the end of that
	// word, at most intlaWordTail bytes; if the word is longer still, drop
	// the cut fragment instead. Only ASCII letters and digits count as word
	// bytes for keyword boundaries, so only they need this.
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

// intlaHasWordPrefix reports whether needle occurs in hay with a word
// boundary on its left (ASCII letters/digits count as word bytes). No right
// boundary is required, so a keyword also matches its inflected or plural
// forms ("passport" in "passports", "personnummer" in "personnumret" is
// listed separately because the stem differs).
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

// intlaIsolated rejects a span that is really a fragment of a longer token:
//
//   - an ASCII letter, digit or underscore touching either edge, or an "@"
//     on either side (part of an e-mail address);
//   - a separator that joins it to more digits ("123-456-789-0",
//     "1234567890.5");
//   - a space-grouped, letter-free match with another digit group right
//     next to it ("030 612 345 678": not a 3-3-3 SIN);
//   - an international dialling prefix in front ("+46 811228-9874"): a
//     phone number;
//   - a URL around it ("https://x.example/p/ABC123456/details",
//     "www.example.com/?id=..."): URLRecognizer covers the whole URL.
//
// Without this a fixed-length ID regex happily matches inside longer
// tokens, and a fragment that outscores the wider finding (phone 0.75, URL
// 0.6) would replace it in conflict resolution and shrink the redaction.
func intlaIsolated(text string, s, e int) bool {
	if s > 0 {
		b := text[s-1]
		if intlaIsWordByte(b) || b == '_' || b == '@' {
			return false
		}
		if intlaIsJoiner(b) && s > 1 && intlaIsDigit(text[s-2]) {
			return false
		}
		if intlaAfterDialPrefix(text, s) {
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
	return !intlaInURL(text, s)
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

// intlaInURL reports whether the whitespace-delimited token that contains
// position s is a URL the way URLRecognizer sees one: it contains "://" or
// starts with "www.".
func intlaInURL(text string, s int) bool {
	i := s
	for i > 0 && !intlaIsSpace(text[i-1]) {
		i--
	}
	tok := text[i:s]
	if strings.Contains(tok, "://") {
		return true
	}
	return len(tok) >= 4 && strings.EqualFold(tok[:4], "www.")
}

func intlaIsSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// intlaAfterDialPrefix reports whether text[:s] ends in "+", one to three
// digits and an optional space or hyphen ("+46 ", "+1-", "+66").
func intlaAfterDialPrefix(text string, s int) bool {
	i := s
	if i > 0 && (text[i-1] == ' ' || text[i-1] == '-') {
		i--
	}
	n := 0
	for i > 0 && n < 4 && intlaIsDigit(text[i-1]) {
		i--
		n++
	}
	return n >= 1 && n <= 3 && i > 0 && text[i-1] == '+'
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
