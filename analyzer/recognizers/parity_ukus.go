package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityUKUS returns the UK and US recognizers added for Presidio parity.
// Entity names follow Presidio's, except the UK postcode, which emits the generic
// POSTAL_CODE. Presidio ships these disabled; anonde enables them behind a
// checksum (ABA) or a hard context gate.
func ParityUKUS() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewUKPostcodeRecognizer(),
		NewUKVehicleRegistrationRecognizer(),
		NewUKPassportRecognizer(),
		NewUKDrivingLicenceRecognizer(),
		NewUSABARoutingRecognizer(),
		NewUSHealthInsuranceMemberIDRecognizer(),
		NewUSPriorAuthorizationRecognizer(),
		NewUSClaimNumberRecognizer(),
		NewUSPrescriptionNumberRecognizer(),
		NewUSReferralNumberRecognizer(),
		NewUSProviderTaxIDRecognizer(),
	}
}

// ukusCueWindow is the cue search distance in bytes, shared with contextGateWindow.
const ukusCueWindow = 48

// ukusPattern is one surface of a UK or US recognizer. Scores stay on the 0.05
// grid: the bench's silent-fallback canary counts off-grid scores as NER output.
type ukusPattern struct {
	re *regexp.Regexp
	// group is the capture group reported as the span; 0 means the whole match.
	group int
	score float64
	// cues, when non-empty, is a hard gate: a match survives only if one occurs within
	// ukusCueWindow bytes, outside the span itself. Unlike the engine's context boost
	// it drops the match at any threshold. Patterns whose regex has the label leave it empty.
	cues []string
	// valid, when set, is checked after the recognizer-level validator.
	valid func(string) bool
	// chain also accepts a match that failed the cue gate when it is listed (see
	// ukusListGap) with an accepted one: "Postcode: DN55 1PT, DN55 1PU".
	chain bool
}

// ukusRecognizer is the shared engine for the UK and US recognizers: it runs every
// pattern, drops URL overlaps and token fragments, applies the validators and cue
// gate, and keeps the highest score per span.
//
// It is deliberately not a ContextProvider: gated matches already have a cue, so a
// boost would only lift them to one capped score. The engine boost is per entity
// type, so POSTAL_CODE still gets USZipRecognizer's English keywords (0.4 -> 0.75).
type ukusRecognizer struct {
	name      string
	entity    string
	languages []string
	patterns  []ukusPattern
	// valid, when set, receives the reported span text; false drops the match.
	valid func(string) bool
}

func (r *ukusRecognizer) Name() string                 { return r.name }
func (r *ukusRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *ukusRecognizer) SupportedLanguages() []string { return r.languages }

func (r *ukusRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	if text == "" {
		return nil, nil
	}
	type span struct{ s, e int }
	best := map[span]float64{}
	var urls [][]int
	urlsDone := false
	for _, p := range r.patterns {
		var cands []ukusCandidate
		for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
			gi := 2 * p.group
			if gi+1 >= len(m) || m[gi] < 0 {
				continue
			}
			s, e := m[gi], m[gi+1]
			if ukusFragment(text, s, e) {
				continue
			}
			if r.valid != nil && !r.valid(text[s:e]) {
				continue
			}
			if p.valid != nil && !p.valid(text[s:e]) {
				continue
			}
			ok := len(p.cues) == 0 || ukusHasCue(text, s, e, p.cues)
			if !ok && !p.chain {
				continue
			}
			if !urlsDone {
				urls, urlsDone = urlRE.FindAllStringIndex(text, -1), true
			}
			rs, rend, inURL := ukusClipToURLs(text, urls, s, e)
			score := p.score
			switch {
			case rs >= rend:
				continue
			case inURL && r.entity == "POSTAL_CODE":
				// The English engine boost would lift this above the URL's 0.6, so a
				// postcode in a URL is left to the URL finding.
				continue
			case inURL:
				score = ukusInURLScore
			}
			cands = append(cands, ukusCandidate{s: rs, e: rend, score: score, ok: ok})
		}
		if p.chain {
			ukusChainLists(text, cands)
		}
		for _, c := range cands {
			if !c.ok {
				continue
			}
			k := span{c.s, c.e}
			if cur, ok := best[k]; !ok || c.score > cur {
				best[k] = c.score
			}
		}
	}
	if len(best) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(best))
	for k, score := range best {
		out = append(out, analyzer.RecognizerResult{
			Start:          k.s,
			End:            k.e,
			Score:          score,
			EntityType:     r.entity,
			RecognizerName: r.name,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].End < out[j].End
	})
	return out, nil
}

// ukusCandidate is a match that passed every filter but possibly the cue gate
// (ok is false then); [s,e) and score are what gets reported.
type ukusCandidate struct {
	s, e  int
	score float64
	ok    bool
}

// ukusChainLists marks a candidate ok when its list neighbour is ok. cands is in
// text order, so a forward and a backward pass spread acceptance along the list.
func ukusChainLists(text string, cands []ukusCandidate) {
	for i := 1; i < len(cands); i++ {
		if !cands[i].ok && cands[i-1].ok && ukusListGap(text[cands[i-1].e:cands[i].s]) {
			cands[i].ok = true
		}
	}
	for i := len(cands) - 2; i >= 0; i-- {
		if !cands[i].ok && cands[i+1].ok && ukusListGap(text[cands[i].e:cands[i+1].s]) {
			cands[i].ok = true
		}
	}
}

// ukusListGap reports whether gap is a list separator: up to 8 bytes of blanks,
// commas, semicolons, slashes, ampersands and quotes, or and/or/und/oder between
// blanks. A line break ends the list.
func ukusListGap(gap string) bool {
	if gap == "" || len(gap) > 8 {
		return false
	}
	t := strings.Trim(gap, " \t,;/&\"'")
	switch strings.ToLower(t) {
	case "", "and", "or", "und", "oder":
	default:
		return false
	}
	if t == "" {
		return true
	}
	// A word needs a blank on each side ("DN55 1PT,and DN55 1PU" is no list).
	i := strings.Index(gap, t)
	j := i + len(t)
	return i > 0 && j < len(gap) && ukusIsBlank(gap[i-1]) && ukusIsBlank(gap[j])
}

func ukusIsBlank(b byte) bool { return b == ' ' || b == '\t' }

// ukusInURLScore sits just below URLRecognizer's 0.6 so the URL finding wins and
// covers the whole URL, yet the value is still reported when the URL recognizer does not run.
const ukusInURLScore = 0.55

// ukusClipToURLs returns the span to report for [s,e) given the URL matches: unchanged
// without overlap, inURL set when wholly inside, else the part outside. urlRE's [^\s]*
// runs across '","' in compact JSON, so a value can be partly covered. rs >= rend
// means nothing is left to report.
func ukusClipToURLs(text string, urls [][]int, s, e int) (rs, rend int, inURL bool) {
	rs, rend = s, e
	for _, u := range urls {
		if u[0] >= rend || u[1] <= rs {
			continue
		}
		switch {
		case u[0] <= rs && u[1] >= rend:
			return s, e, true
		case u[0] <= rs:
			rs = u[1]
		case u[1] >= rend:
			rend = u[0]
		}
		// A URL strictly inside leaves the match whole: it starts first and outscores the URL.
	}
	for i := rs; i < rend; i++ {
		if !ukusIsTrim(text[i]) {
			return rs, rend, false
		}
	}
	return rs, rs, false
}

func ukusIsTrim(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '"' || b == '\''
}

// ukusHasCue is hasLocalContextCueExcludingSelf with key names split into words
// ("passportNumber", "PASSPORT_NO"), since the shared matcher treats '_' as part of a word.
func ukusHasCue(text string, s, e int, cues []string) bool {
	lo := s - ukusCueWindow
	if lo < 0 {
		lo = 0
	}
	hi := e + ukusCueWindow
	if hi > len(text) {
		hi = len(text)
	}
	before, after := ukusSplitKeys(text[lo:s]), ukusSplitKeys(text[e:hi])
	for _, c := range cues {
		c = strings.ToLower(c)
		if ukusCueMatch(before, c) || ukusCueMatch(after, c) {
			return true
		}
	}
	return false
}

// ukusCueSuffixes may follow a cue glued inside one key ("passportnumber", "ROUTINGNO").
var ukusCueSuffixes = []string{"number", "nummer", "num", "nbr", "no", "nr", "id", "plate"}

// ukusCueMatch reports whether cue occurs in lower-cased w, also with a multi-word cue's
// blanks removed and a ukusCueSuffixes suffix glued on, for separator-less keys
// ("driverlicense"). Word boundaries still apply: "st" misses "first".
func ukusCueMatch(w, cue string) bool {
	if hasContextCue(w, cue) {
		return true
	}
	form := strings.Join(strings.Fields(cue), "")
	if form == "" {
		return false
	}
	for off := 0; off < len(w); {
		i := strings.Index(w[off:], form)
		if i < 0 {
			return false
		}
		i += off
		off = i + 1
		if !isCueBoundary(w, i-1) {
			continue
		}
		j := i + len(form)
		if form != cue && isCueBoundary(w, j) {
			return true
		}
		for _, suf := range ukusCueSuffixes {
			if strings.HasPrefix(w[j:], suf) && isCueBoundary(w, j+len(suf)) {
				return true
			}
		}
	}
	return false
}

// ukusSplitKeys lower-cases w and turns '_' and lower-to-upper case changes
// into spaces.
func ukusSplitKeys(w string) string {
	var b strings.Builder
	b.Grow(len(w) + 8)
	for i := 0; i < len(w); i++ {
		c := w[i]
		switch {
		case c == '_':
			b.WriteByte(' ')
		case c >= 'A' && c <= 'Z':
			if i > 0 && w[i-1] >= 'a' && w[i-1] <= 'z' {
				b.WriteByte(' ')
			}
			b.WriteByte(c + ('a' - 'A'))
		default:
			b.WriteByte(c)
		}
	}
	return strings.ToLower(b.String())
}

// ukusFragment reports whether [s,e) is only part of a longer token: joined to a letter
// or digit by '-', '/', '.' or '_' ("XYZ-123456789", "123456789.pdf"; a '.' before the
// span only joins digits, so "Passport No.123456789" stays a label), directly after
// '+', or a digit-leading span after a short number group ("+999 123456789").
// Dropping it leaves the token whole to the recognizer that matched all of it.
func ukusFragment(text string, s, e int) bool {
	if s > 0 {
		c := text[s-1]
		if c == '+' {
			return true
		}
		if ukusIsJoiner(c) && s >= 2 {
			p := text[s-2]
			if (c == '.' && p >= '0' && p <= '9') || (c != '.' && ukusIsAlnum(p)) {
				return true
			}
		}
	}
	if e+1 < len(text) && ukusIsJoiner(text[e]) && ukusIsAlnum(text[e+1]) {
		return true
	}
	if s >= len(text) || text[s] < '0' || text[s] > '9' {
		return false
	}
	i, blanks := s, 0
	for i > 0 && blanks < 2 && (text[i-1] == ' ' || text[i-1] == '\t') {
		i--
		blanks++
	}
	if blanks == 0 {
		return false
	}
	j, digits := i, 0
	for j > 0 && i-j < 7 && ukusIsNumGroupByte(text[j-1]) {
		j--
		if text[j] >= '0' && text[j] <= '9' {
			digits++
		}
	}
	if digits == 0 || i-j > 6 {
		return false
	}
	// A ')' with no '(' closes a parenthetical ("(valid to 2031) 123456789"),
	// not a phone group such as "(0)".
	if g := text[j:i]; strings.Contains(g, ")") && !strings.Contains(g, "(") {
		return false
	}
	// The group must stand alone, not end a word such as "Nr2".
	return j == 0 || !ukusIsAlnum(text[j-1])
}

func ukusIsJoiner(b byte) bool { return b == '-' || b == '/' || b == '.' || b == '_' }

func ukusIsAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func ukusIsNumGroupByte(b byte) bool {
	return (b >= '0' && b <= '9') || b == '+' || b == '(' || b == ')'
}
