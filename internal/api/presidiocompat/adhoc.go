package presidiocompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Caps on request-supplied matchers; a request over a cap is refused, never
// answered with a truncated result.
const (
	maxAdHocRecognizers = 50
	maxPatterns         = 50
	maxRegexBytes       = 4096
	maxListTerms        = 5000
	maxTermBytes        = 512
	maxContextWords     = 200
	maxContextWordBytes = 100
	// maxRegexSourceBytes caps the regex source bytes of one request.
	maxRegexSourceBytes = 64 << 10
	maxAdHocFindings    = 50000
	// regexTimeBudget caps time spent in request-supplied regexes.
	regexTimeBudget = 30 * time.Second
)

var errTooManyFindings = fmt.Errorf("ad-hoc recognizers matched more than %d times", maxAdHocFindings)

type sourceBudget struct{ used int }

func (b *sourceBudget) take(n int, where string) *apiError {
	b.used += n
	if b.used > maxRegexSourceBytes {
		return newAPIError(http.StatusBadRequest, fmt.Sprintf(
			"%s: the request's patterns, deny lists and regex allow list exceed %d bytes together", where, maxRegexSourceBytes))
	}
	return nil
}

// adHocJSON is one ad_hoc_recognizers entry; unknown keys are rejected, as
// Presidio does.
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

type adHocPattern struct {
	name  string
	regex string // as sent, for the decision process
	re    *pyRegex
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
	// reqHit is the index in context of the first word in the request's
	// context words, or -1.
	reqHit int
}

func parseAdHoc(raws []json.RawMessage, src *sourceBudget) ([]*adHocRecognizer, *apiError) {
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
		rec := &adHocRecognizer{name: "PatternRecognizer", language: "en", flags: defaultRegexFlags, reqHit: -1}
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
		if err := validateRegexFlags(rec.flags); err != nil {
			return nil, newAPIError(http.StatusBadRequest, where+".global_regex_flags: "+err.Error())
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
			if aerr := src.take(len(*p.Regex), pwhere); aerr != nil {
				return nil, aerr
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
			p, aerr := compileDenyList(in.DenyList, rec.flags, where+".deny_list", src)
			if aerr != nil {
				return nil, aerr
			}
			if p != nil {
				p.score = score
				rec.patterns = append(rec.patterns, *p)
			}
		}
		ctx, aerr := parseContextWords(in.Context, where+".context")
		if aerr != nil {
			return nil, aerr
		}
		rec.context = ctx
		out = append(out, rec)
	}
	return out, nil
}

func parseContextWords(words []string, where string) ([]string, *apiError) {
	if len(words) > maxContextWords {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: at most %d words", where, maxContextWords))
	}
	var out []string
	for _, c := range words {
		if len(c) > maxContextWordBytes {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: words of at most %d bytes", where, maxContextWordBytes))
		}
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

func decodeStrict(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// compileDenyList builds the matcher for Presidio's deny-list regex
// (?:^|(?<=\W))(t1|t2)(?:(?=\W)|$). There are no lookarounds, so the right
// boundary is a consumed non-word character and the left one is checked in
// code (denyListMatches). Matching runs on the original string, so offsets
// are caller byte offsets (no case-folded copy: ẞ, İ, K change length).
// Returns nil when every term is empty.
func compileDenyList(terms []string, flags int, where string, src *sourceBudget) (*adHocPattern, *apiError) {
	if len(terms) > maxListTerms {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: at most %d terms", where, maxListTerms))
	}
	if err := validateRegexFlags(flags); err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		if len(t) > maxTermBytes {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("%s: term longer than %d bytes", where, maxTermBytes))
		}
		if !utf8.ValidString(t) {
			return nil, newAPIError(http.StatusBadRequest, where+": term is not valid UTF-8")
		}
		if aerr := src.take(len(t)+1, where); aerr != nil {
			return nil, aerr
		}
		if t == "" {
			// An empty alternative matches only "", which Presidio skips.
			continue
		}
		quoted = append(quoted, quoteDenyTerm(t, flags))
	}
	if len(quoted) == 0 {
		return nil, nil
	}
	word := classBodies()["w"].pos
	if flags&pyASCII != 0 {
		word = classBodies()["aw"].pos
	}
	// Group 1 is the term; the trailing group is the right boundary.
	re, err := compilePy(`(`+strings.Join(quoted, "|")+`)(?:[^`+word+`]|\z)`, flags)
	if err != nil {
		return nil, newAPIError(http.StatusBadRequest, where+": "+err.Error())
	}
	return &adHocPattern{name: "deny_list", regex: strings.Join(terms, "|"), re: re, deny: true}, nil
}

// quoteDenyTerm escapes a term; under IGNORECASE each character becomes its
// Python case class (foldLiteral).
func quoteDenyTerm(term string, flags int) string {
	if flags&pyIgnoreCase == 0 {
		return regexp.QuoteMeta(term)
	}
	var b strings.Builder
	for _, r := range term {
		b.WriteString(foldLiteral(r, flags&pyASCII != 0))
	}
	return b.String()
}

// denyListMatches returns non-overlapping byte spans, left to right, as
// Presidio's finditer.
func denyListMatches(re *pyRegex, text string, b *matchBudget) ([][2]int, error) {
	m := re.matcher()
	var out [][2]int
	pos := 0
	for pos <= len(text) {
		caps, ok, err := m.find(text, pos, b)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		start, end := caps[2], caps[3]
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:start])
			if isPyWord(prev, re.ascii) {
				// Left boundary fails; a match may still start at the next character.
				_, size := decodeAt(text, start)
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
		// Resume after the term: Presidio's lookahead does not consume the boundary
		// character, so a term may start right after it ("a,b").
		if end <= pos {
			_, size := decodeAt(text, pos)
			if size == 0 {
				break
			}
			end = pos + size
		}
		pos = end
	}
	return out, nil
}

type adHocMatch struct {
	start, end    int
	score         float64
	originalScore float64
	pattern       adHocPattern
	contextWord   string
}

// textTokens is the word tokenisation of one text, computed lazily and
// shared by all ad-hoc recognizers.
type textTokens struct {
	text   string
	starts []int32
	ends   []int32
	lower  map[int]string
	done   bool
}

func (t *textTokens) build() {
	if t.done {
		return
	}
	t.done = true
	t.lower = map[int]string{}
	start := -1
	for i, r := range t.text {
		if isPyWord(r, false) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			t.starts, t.ends = append(t.starts, int32(start)), append(t.ends, int32(i))
			start = -1
		}
	}
	if start >= 0 {
		t.starts, t.ends = append(t.starts, int32(start)), append(t.ends, int32(len(t.text)))
	}
}

func (t *textTokens) word(i int) string {
	if w, ok := t.lower[i]; ok {
		return w
	}
	w := strings.ToLower(t.text[t.starts[i]:t.ends[i]])
	t.lower[i] = w
	return w
}

// window returns the token a match at byte start begins in (or the next)
// and up to n before it, as Presidio does. Tokens stand in for spaCy's: no
// lemmatisation or stop-word filtering.
func (t *textTokens) window(start, n int) []int {
	t.build()
	if len(t.starts) == 0 {
		return nil
	}
	idx := sort.Search(len(t.ends), func(i int) bool { return int(t.ends[i]) > start })
	if idx == len(t.ends) {
		idx = len(t.ends) - 1
	}
	out := make([]int, 0, n+1)
	for i := idx; i >= 0 && len(out) < n+1; i-- {
		out = append(out, i)
	}
	return out
}

// analyze runs every pattern over text with Presidio's context enhancement;
// found counts ad-hoc matches for maxAdHocFindings.
func (rec *adHocRecognizer) analyze(text string, toks *textTokens, b *matchBudget, found *int) ([]adHocMatch, error) {
	var out []adHocMatch
	for _, p := range rec.patterns {
		if p.score <= 0 {
			continue // Presidio drops results whose score is the minimum (0)
		}
		var spans [][2]int
		var err error
		if p.deny {
			spans, err = denyListMatches(p.re, text, b)
		} else {
			spans, err = p.re.findAll(text, b)
		}
		if err != nil {
			return nil, err
		}
		if *found += len(spans); *found > maxAdHocFindings {
			return nil, errTooManyFindings
		}
		for _, sp := range spans {
			out = append(out, adHocMatch{start: sp[0], end: sp[1], score: p.score, originalScore: p.score, pattern: p})
		}
	}
	if len(rec.context) == 0 || len(out) == 0 {
		return out, nil
	}
	// hits caches the first context word index per token (-1 for none).
	hits := map[int]int{}
	for i := range out {
		if err := b.spend(contextPrefixCount + 1); err != nil {
			return nil, err
		}
		best := rec.reqHit
		for _, ti := range toks.window(out[i].start, contextPrefixCount) {
			h, ok := hits[ti]
			if !ok {
				h = firstContained(rec.context, toks.word(ti))
				hits[ti] = h
			}
			if h >= 0 && (best < 0 || h < best) {
				best = h
			}
		}
		if best >= 0 {
			out[i].contextWord = rec.context[best]
			out[i].score = boostedScore(out[i].score)
		}
	}
	return out, nil
}

// firstContained returns the index of the first word that is a substring of
// w (Presidio's default matching), or -1.
func firstContained(words []string, w string) int {
	for i, c := range words {
		if strings.Contains(w, c) {
			return i
		}
	}
	return -1
}

func firstInAny(words, ws []string) int {
	for i, c := range words {
		for _, w := range ws {
			if strings.Contains(w, c) {
				return i
			}
		}
	}
	return -1
}

// Presidio's LemmaContextAwareEnhancer defaults.
const (
	contextSimilarityFactor = 0.35
	minScoreWithContext     = 0.4
	contextPrefixCount      = 5
)

// boostedScore applies Presidio's context boost: +0.35, min 0.4, max 1.0.
func boostedScore(score float64) float64 {
	score += contextSimilarityFactor
	score = math.Max(score, minScoreWithContext)
	return math.Min(score, 1.0)
}

// budgetError maps a matching error to a client error, or nil when it is
// not the request's fault.
func budgetError(err error) *apiError {
	switch {
	case errors.Is(err, errRegexBudget):
		return newAPIError(http.StatusBadRequest, fmt.Sprintf(
			"this request's ad-hoc recognizers, context words, allow list and entity filter took longer than %s; shorten the text or simplify the patterns", regexTimeBudget))
	case errors.Is(err, errTooManyFindings):
		return newAPIError(http.StatusBadRequest, err.Error()+"; narrow the patterns or split the text")
	}
	return nil
}
