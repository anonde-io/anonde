package presidiocompat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Python regex flag bits as Presidio passes them (Presidio compiles with
// the third-party `regex` module, whose ASCII bit is 128, not the stdlib
// re's 256).
const (
	pyIgnoreCase = 2
	pyMultiline  = 8
	pyDotAll     = 16
	pyUnicode    = 32   // the default for str patterns; no-op
	pyASCII      = 128  // Go's \w \d \s \b are already ASCII-only; no-op
	pyVersion0   = 8192 // the `regex` module's default behaviour; no-op

	// defaultRegexFlags is Presidio's default for ad-hoc patterns, deny
	// lists and allow-list regexes: DOTALL | MULTILINE | IGNORECASE.
	defaultRegexFlags = pyDotAll | pyMultiline | pyIgnoreCase
)

// Caps on request-supplied matchers. RE2 matching is linear, so these
// bound compile cost and memory, not matching time.
const (
	maxAdHocRecognizers = 50
	maxPatterns         = 50
	maxRegexBytes       = 4096
	maxListTerms        = 5000
	maxTermBytes        = 512
	maxContextWords     = 200
)

// regexFlagPrefix translates a Python flag bitmask into an RE2 inline
// flag group. Flags RE2 cannot honour (VERBOSE, LOCALE, fuzzy matching,
// …) are rejected rather than dropped.
func regexFlagPrefix(flags int) (string, error) {
	const supported = pyIgnoreCase | pyMultiline | pyDotAll | pyUnicode | pyASCII | pyVersion0
	if flags < 0 || flags&^supported != 0 {
		return "", fmt.Errorf("regex flags %d are not supported: anonde accepts IGNORECASE (2), MULTILINE (8), DOTALL (16), UNICODE (32), ASCII (128) and VERSION0 (8192)", flags)
	}
	var b strings.Builder
	if flags&pyIgnoreCase != 0 {
		b.WriteByte('i')
	}
	if flags&pyMultiline != 0 {
		b.WriteByte('m')
	}
	if flags&pyDotAll != 0 {
		b.WriteByte('s')
	}
	if b.Len() == 0 {
		return "", nil
	}
	return "(?" + b.String() + ")", nil
}

// compileRequestRegex compiles a request-supplied Python regex as RE2
// under the given flags. A compile error names RE2, because the usual
// cause is Python-only syntax (lookarounds, backreferences, \Z, atomic
// groups), which RE2 does not support.
func compileRequestRegex(expr string, flags int, where string, maxLen int) (*regexp.Regexp, *apiError) {
	if len(expr) > maxLen {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: regex longer than %d bytes", where, maxLen))
	}
	prefix, err := regexFlagPrefix(flags)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	re, err := regexp.Compile(prefix + expr)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf(
			"%s: invalid regex for anonde's RE2 engine (lookarounds, backreferences and other Python-only syntax are not supported): %v",
			where, err))
	}
	return re, nil
}

// adHocJSON is one entry of ad_hoc_recognizers, the fields Presidio's
// PatternRecognizer accepts. Unknown keys are rejected (Presidio raises a
// TypeError for them too).
type adHocJSON struct {
	Name              *string           `json:"name"`
	SupportedLanguage *string           `json:"supported_language"`
	Patterns          []json.RawMessage `json:"patterns"`
	DenyList          []string          `json:"deny_list"`
	DenyListScore     *float64          `json:"deny_list_score"`
	Context           []string          `json:"context"`
	SupportedEntity   *string           `json:"supported_entity"`
	SupportedEntities []string          `json:"supported_entities"`
	GlobalRegexFlags  *int              `json:"global_regex_flags"`
	// Accepted for compatibility, not used: they only tag the recognizer.
	Version     *string `json:"version"`
	CountryCode *string `json:"country_code"`
}

type patternJSON struct {
	Name  *string  `json:"name"`
	Regex *string  `json:"regex"`
	Score *float64 `json:"score"`
}

// adHocPattern is one compiled pattern of an ad-hoc recognizer.
type adHocPattern struct {
	name  string
	regex string // as sent, for the decision process
	re    *regexp.Regexp
	score float64
	deny  bool // the deny-list pseudo-pattern
}

// adHocRecognizer is a request-scoped Presidio PatternRecognizer.
type adHocRecognizer struct {
	name     string
	entity   string
	language string
	flags    int
	patterns []adHocPattern
	context  []string // lower-cased
}

// parseAdHoc validates and compiles the request's ad-hoc recognizers.
func parseAdHoc(raws []json.RawMessage) ([]*adHocRecognizer, *apiError) {
	if len(raws) > maxAdHocRecognizers {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("ad_hoc_recognizers: at most %d recognizers per request", maxAdHocRecognizers))
	}
	out := make([]*adHocRecognizer, 0, len(raws))
	for i, raw := range raws {
		where := fmt.Sprintf("ad_hoc_recognizers[%d]", i)
		var in adHocJSON
		if err := decodeStrict(raw, &in); err != nil {
			return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
		}
		rec := &adHocRecognizer{name: "PatternRecognizer", language: "en", flags: defaultRegexFlags}
		if in.Name != nil && *in.Name != "" {
			rec.name = *in.Name
		}
		if in.SupportedLanguage != nil && *in.SupportedLanguage != "" {
			rec.language = normalizeLanguage(*in.SupportedLanguage)
		}
		switch {
		case in.SupportedEntity != nil && len(in.SupportedEntities) > 0:
			return nil, newAPIError(http.StatusBadRequest, where+": send supported_entity or supported_entities, not both")
		case in.SupportedEntity != nil:
			rec.entity = *in.SupportedEntity
		case len(in.SupportedEntities) > 0:
			rec.entity = in.SupportedEntities[0]
		}
		if strings.TrimSpace(rec.entity) == "" {
			return nil, newAPIError(http.StatusBadRequest, where+": supported_entity is required")
		}
		if in.GlobalRegexFlags != nil {
			rec.flags = *in.GlobalRegexFlags
		}
		if len(in.Patterns) == 0 && len(in.DenyList) == 0 {
			return nil, newAPIError(http.StatusBadRequest, where+": patterns or deny_list is required")
		}
		if len(in.Patterns) > maxPatterns {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: at most %d patterns per recognizer", where, maxPatterns))
		}
		for j, praw := range in.Patterns {
			pwhere := fmt.Sprintf("%s.patterns[%d]", where, j)
			var p patternJSON
			if err := decodeStrict(praw, &p); err != nil {
				return nil, newAPIError(http.StatusBadRequest, pwhere+": "+err.Error())
			}
			if p.Name == nil || p.Regex == nil || p.Score == nil {
				return nil, newAPIError(http.StatusBadRequest, pwhere+": name, regex and score are required")
			}
			if *p.Score < 0 || *p.Score > 1 {
				return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: score %v is outside [0, 1]", pwhere, *p.Score))
			}
			re, aerr := compileRequestRegex(*p.Regex, rec.flags, pwhere, maxRegexBytes)
			if aerr != nil {
				return nil, aerr
			}
			rec.patterns = append(rec.patterns, adHocPattern{name: *p.Name, regex: *p.Regex, re: re, score: *p.Score})
		}
		if len(in.DenyList) > 0 {
			score := 1.0
			if in.DenyListScore != nil {
				score = *in.DenyListScore
			}
			if score < 0 || score > 1 {
				return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: deny_list_score %v is outside [0, 1]", where, score))
			}
			p, aerr := compileDenyList(in.DenyList, rec.flags, where+".deny_list")
			if aerr != nil {
				return nil, aerr
			}
			if p != nil {
				p.score = score
				rec.patterns = append(rec.patterns, *p)
			}
		}
		if len(in.Context) > maxContextWords {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: at most %d context words", where, maxContextWords))
		}
		for _, c := range in.Context {
			if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
				rec.context = append(rec.context, c)
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// decodeStrict decodes one sub-object, rejecting unknown keys.
func decodeStrict(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// wordClass is the character class of a Unicode "word" character, the
// complement of Python's \W: letters, marks, digits and connector
// punctuation (the underscore). RE2's \w is ASCII-only, so the deny-list
// boundary uses this class instead.
const wordClass = `\p{L}\p{M}\p{N}\p{Pc}`

// isWordRune is wordClass as a predicate.
func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || unicode.Is(unicode.Pc, r)
}

// compileDenyList builds the matcher for a deny list. Presidio turns a
// deny list into the regex
//
//	(?:^|(?<=\W))(term1|term2|…)(?:(?=\W)|$)
//
// RE2 has no lookarounds, so the right boundary is matched as a consumed
// non-word character (or end of text) and the left boundary is checked
// in code (see denyListMatches). Alternation keeps leftmost-first order,
// which RE2 implements exactly as Python's backtracking does. Matching
// runs on the original string, so offsets are byte offsets of the
// caller's text by construction: no case-folded copy whose byte length
// could differ (ẞ, İ, K) is ever indexed.
//
// Returns nil when every term is empty.
func compileDenyList(terms []string, flags int, where string) (*adHocPattern, *apiError) {
	if len(terms) > maxListTerms {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: at most %d terms", where, maxListTerms))
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		if len(t) > maxTermBytes {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: term longer than %d bytes", where, maxTermBytes))
		}
		if t == "" {
			// An empty alternative only ever matches the empty string,
			// which Presidio skips.
			continue
		}
		quoted = append(quoted, quoteDenyTerm(t, flags&pyIgnoreCase != 0))
	}
	if len(quoted) == 0 {
		return nil, nil
	}
	prefix, err := regexFlagPrefix(flags)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	// Group 1 is the term; the trailing group is the right boundary.
	expr := prefix + `(` + strings.Join(quoted, "|") + `)(?:[^` + wordClass + `]|\z)`
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	return &adHocPattern{name: "deny_list", regex: strings.Join(terms, "|"), re: re, deny: true}, nil
}

// pyTurkishI lists, for the four Turkish i letters, every letter the
// Python `regex` module matches case-insensitively. Its pairing is not an
// equivalence (i~İ and i~I, but I!~İ), and RE2's simple folding pairs
// none of them with the other dotted / dotless forms, so a deny-list term
// spells these out explicitly. Every other letter folds the same way in
// both engines (checked against the vectors in testdata).
var pyTurkishI = map[rune]string{
	'i': "iIİ",
	'I': "Iiı",
	'İ': "İi",
	'ı': "ıI",
}

// quoteDenyTerm escapes a deny-list term for RE2, spelling out the
// Turkish i letters when matching ignores case.
func quoteDenyTerm(term string, ignoreCase bool) string {
	if !ignoreCase || !strings.ContainsAny(term, "iIİı") {
		return regexp.QuoteMeta(term)
	}
	var b strings.Builder
	for _, r := range term {
		if set, ok := pyTurkishI[r]; ok {
			b.WriteString("(?-i:[" + set + "])")
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	return b.String()
}

// denyListMatches returns the byte spans of every deny-list match in
// text, non-overlapping, left to right, as Presidio's finditer reports
// them.
func denyListMatches(re *regexp.Regexp, text string) [][2]int {
	var out [][2]int
	pos := 0
	for pos <= len(text) {
		loc := re.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		start, end := pos+loc[2], pos+loc[3]
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:start])
			if isWordRune(prev) {
				// Left boundary fails here; a match may still start on
				// the next character.
				_, size := utf8.DecodeRuneInString(text[start:])
				if size == 0 {
					break
				}
				pos = start + size
				continue
			}
		}
		if end > start {
			out = append(out, [2]int{start, end})
		}
		// Resume after the term, not after the consumed boundary
		// character: Presidio's lookahead does not consume it, so a term
		// may start right after it ("a,b").
		if end == pos {
			_, size := utf8.DecodeRuneInString(text[end:])
			if size == 0 {
				break
			}
			end += size
		}
		pos = end
	}
	return out
}

// adHocMatch is one ad-hoc finding in byte offsets, with what the
// decision process reports about it.
type adHocMatch struct {
	start, end    int
	score         float64
	originalScore float64
	pattern       adHocPattern
	contextWord   string
}

// analyze runs every pattern of the recognizer over text and applies
// Presidio's context enhancement. reqContext is the request's context
// words, lower-cased.
func (rec *adHocRecognizer) analyze(text string, reqContext []string) []adHocMatch {
	var out []adHocMatch
	for _, p := range rec.patterns {
		var spans [][2]int
		if p.deny {
			spans = denyListMatches(p.re, text)
		} else {
			for _, loc := range p.re.FindAllStringIndex(text, -1) {
				if loc[1] > loc[0] { // Presidio skips empty matches
					spans = append(spans, [2]int{loc[0], loc[1]})
				}
			}
		}
		for _, sp := range spans {
			if p.score <= 0 {
				// Presidio drops results whose score is the minimum (0).
				continue
			}
			out = append(out, adHocMatch{start: sp[0], end: sp[1], score: p.score, originalScore: p.score, pattern: p})
		}
	}
	if len(rec.context) == 0 || len(out) == 0 {
		return out
	}
	toks := wordTokens(text)
	for i := range out {
		window := precedingWords(toks, out[i].start, contextPrefixCount)
		window = append(window, reqContext...)
		if w := supportiveWord(rec.context, window); w != "" {
			out[i].contextWord = w
			out[i].score = boostedScore(out[i].score)
		}
	}
	return out
}

// Presidio's LemmaContextAwareEnhancer defaults.
const (
	contextSimilarityFactor = 0.35
	minScoreWithContext     = 0.4
	contextPrefixCount      = 5
)

// boostedScore applies Presidio's context boost: +0.35, at least 0.4, at
// most 1.0.
func boostedScore(score float64) float64 {
	score += contextSimilarityFactor
	score = math.Max(score, minScoreWithContext)
	return math.Min(score, 1.0)
}

// supportiveWord returns the first recognizer context word that is a
// substring of any window word (Presidio's default "substring" matching
// mode), or "".
func supportiveWord(recContext, window []string) string {
	for _, c := range recContext {
		for _, w := range window {
			if strings.Contains(w, c) {
				return c
			}
		}
	}
	return ""
}

// wordToken is one word of the text: a maximal run of word characters.
type wordToken struct {
	start, end int // bytes
	lower      string
}

// wordTokens splits text into words. It stands in for spaCy's tokens and
// lemmas: no lemmatisation and no stop-word filtering, so the window
// counts every word (documented as an approximation).
func wordTokens(text string) []wordToken {
	var toks []wordToken
	start := -1
	for i, r := range text {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			toks = append(toks, wordToken{start: start, end: i, lower: strings.ToLower(text[start:i])})
			start = -1
		}
	}
	if start >= 0 {
		toks = append(toks, wordToken{start: start, end: len(text), lower: strings.ToLower(text[start:])})
	}
	return toks
}

// precedingWords returns the token the match starts in (or the first
// token after its start) and up to n tokens before it, as Presidio's
// window does: the entity's own token is included so a context word glued
// to the match still counts.
func precedingWords(toks []wordToken, start, n int) []string {
	idx := -1
	for i, t := range toks {
		if t.start == start || start < t.end {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = len(toks) - 1
	}
	var out []string
	for i := idx; i >= 0 && len(out) < n+1; i-- {
		out = append(out, toks[i].lower)
	}
	return out
}
