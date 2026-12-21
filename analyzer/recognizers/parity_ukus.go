package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Owner: lane L6 (UK + US recognizers) of the Presidio-parity work. Lane L6 edits this
// function's body and its own new files only. New package-level
// identifiers that are not constructors carry the "ukus" prefix, because
// package recognizers is shared by five lanes.

// ParityUKUS returns the recognizers lane L6 adds to the default engine.
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
// Entity names follow Presidio's supported_entity strings, except the UK
// postcode, which emits anonde's generic POSTAL_CODE. Presidio ships all of
// these disabled by default; anonde enables them, and keeps precision with a
// checksum (ABA) or a hard context gate (everything else).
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

// ukusCueWindow is how many bytes on each side of a match are searched for a
// context cue. It matches the validatedRecognizer gate (contextGateWindow), so
// every hard-gated recognizer in the package sees the same neighbourhood.
const ukusCueWindow = 48

// ukusPattern is one surface of an L6 recognizer.
//
// Scores sit on the 0.05 grid on purpose: the bench's silent-fallback canary
// counts any off-grid score as NER output, so a pattern score such as 0.81
// would hide a dead NER backend.
type ukusPattern struct {
	re *regexp.Regexp
	// group is the capture group reported as the span; 0 reports the whole
	// match. Label-anchored patterns match "Claim #: 123456" and report only
	// the value.
	group int
	score float64
	// cues, when non-empty, is a hard gate: a match survives only if one of
	// these words or phrases occurs within ukusCueWindow bytes of it, outside
	// the span itself (so a span cannot vouch for itself). Unlike the
	// engine's context boost, this gate drops the match whatever the score
	// threshold is. Patterns whose regex already contains the label leave
	// cues empty.
	cues []string
	// chain, when set, also accepts a match that failed the cue gate if it
	// sits in a list with an accepted match of the same pattern: only
	// separators (see ukusListGap) between them. "Postcode: DN55 1PT,
	// DN55 1PU, DN55 1PW" puts every item after the first beyond reach of the
	// cue, yet each is as much a postcode as the first.
	chain bool
}

// ukusRecognizer is the shared engine for the L6 recognizers. It runs every
// pattern, drops matches inside URLs and fragments of longer tokens, applies
// the optional validator and the per-pattern cue gate, and keeps the highest
// score per span.
//
// It deliberately does not implement analyzer.ContextProvider. Every gated
// match already has its cue nearby, so an engine boost would only lift all of
// them to the same capped score and make ties with other recognizers harder
// to predict. Fixed scores keep the conflict winner deterministic.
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
	for _, p := range r.patterns {
		var cands []ukusCandidate
		for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
			gi := 2 * p.group
			if gi+1 >= len(m) || m[gi] < 0 {
				continue
			}
			s, e := m[gi], m[gi+1]
			if ukusInURL(text, s, e) || ukusFragment(text, s, e) {
				continue
			}
			if r.valid != nil && !r.valid(text[s:e]) {
				continue
			}
			ok := len(p.cues) == 0 || hasLocalContextCueExcludingSelf(text, s, e, ukusCueWindow, ukusCueWindow, p.cues)
			if !ok && !p.chain {
				continue
			}
			cands = append(cands, ukusCandidate{s: s, e: e, ok: ok})
		}
		if p.chain {
			ukusChainLists(text, cands)
		}
		for _, c := range cands {
			if !c.ok {
				continue
			}
			k := span{c.s, c.e}
			if cur, ok := best[k]; !ok || p.score > cur {
				best[k] = p.score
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

// ukusCandidate is one match of a pattern that passed every filter except,
// possibly, the cue gate (ok is false then).
type ukusCandidate struct {
	s, e int
	ok   bool
}

// ukusChainLists marks a candidate ok when its neighbour in the list is ok and
// only separators lie between them. cands is in text order (FindAll returns
// non-overlapping matches left to right), so one forward and one backward pass
// spread acceptance along a whole list in both directions.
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

// ukusListGap reports whether gap is a list separator: at most 8 bytes of
// blanks, commas, semicolons, slashes, ampersands and quotes, or one of the
// words and / or / und / oder between blanks. A line break ends the list.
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

// ukusInURL reports whether [s,e) sits in a whitespace-delimited token that
// is a URL. The URL recognizer scores 0.6, and the conflict resolver lets a
// higher-scoring span that starts later replace it outright, which would
// leave the rest of the URL unredacted. Skipping the inner match keeps the
// whole URL covered by the URL finding.
func ukusInURL(text string, s, e int) bool {
	lo := s
	for lo > 0 && !ukusIsSpace(text[lo-1]) {
		lo--
	}
	hi := e
	for hi < len(text) && !ukusIsSpace(text[hi]) {
		hi++
	}
	tok := text[lo:hi]
	if strings.Contains(tok, "://") {
		return true
	}
	return len(tok) >= 4 && strings.EqualFold(tok[:4], "www.")
}

// ukusFragment reports whether [s,e) is only part of a longer token:
//
//   - joined to a letter or digit by '-', '/', '.' or '_' on either side
//     ("XYZ-123456789", "XYZ123456789-01", "123456789.pdf"), except that a
//     '.' before the span only joins digits ("0080.918965549"), so an
//     abbreviated label stays a label ("Passport No.123456789");
//   - directly after a '+' (an international phone number);
//   - for a span that starts with a digit, one or two blanks after a short
//     number group ("+86 122527522", "0080 123456789", "(0) 123456789").
//
// RemoveConflicts lets a higher-scoring span replace an overlapping one
// outright, and a same-start shorter span with a higher score sorts first and
// wins. Either way the longer span's overhang ("+86 ", "-01") would go
// unredacted if this fragment won. Dropping the fragment leaves the token to
// the recognizer that matched all of it (phone, URL, DEClinicalID), or, when
// none did, to whatever the engine found before lane L6: never less coverage
// than without these recognizers.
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
	// Step back over one or two blanks, then over a run of [0-9+()].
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

func ukusIsSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}
