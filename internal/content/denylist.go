package content

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Request-supplied deny lists are matched here rather than through
// analyzer.AnalysisConfig.DenyList. The analyzer's scanner has two
// problems for an API surface: it reports hits at offsets in a
// lower-cased copy of the text, which drift after "ẞ", "İ" and similar
// runes; and it feeds score-1.0 hits into RemoveConflicts, which drops a
// longer, lower-scored PERSON / URL / address span whole when a deny
// term sits inside it, so adding a term would redact LESS. The matcher
// below maps every hit to exact offsets, and MergeDenyListFindings only
// ever widens coverage.

const (
	// MaxDenyListHits caps deny_list findings per request, so a one-letter
	// term over a large body cannot allocate a finding per byte. Overlapping
	// occurrences of a term count once (Find merges them), so a periodic
	// term ("aa" in "aaaa…") does not reach it; separate occurrences each
	// count. Past the cap the request fails rather than leave hits in clear.
	MaxDenyListHits = 100_000
	// maxANSIPasses bounds how deeply nested ANSI escape sequences are
	// unwrapped before matching (each pass can expose a new sequence, as
	// in "\x1b[\x1b[1m1m"); deeper nesting is refused.
	maxANSIPasses = 8

	denyListEntity     = "DENY_LIST"
	denyListRecognizer = "DenyListScanner"
)

var (
	// ErrDenyListTooManyHits is returned once a request's deny_list has
	// produced more than MaxDenyListHits findings.
	ErrDenyListTooManyHits = fmt.Errorf("deny_list matched more than %d times; use longer, more specific terms", MaxDenyListHits)
	// ErrDenyListNestedEscapes is returned when text nests ANSI escape
	// sequences too deeply to match deny_list terms through them.
	ErrDenyListNestedEscapes = errors.New("deny_list: content nests ANSI escape sequences too deeply to match terms through them")
)

// DenyListMatcher finds deny_list terms. Build one per request: it counts
// hits across every Find call against MaxDenyListHits. Not safe for
// concurrent use.
type DenyListMatcher struct {
	needles []string
	hits    int
}

// NewDenyListMatcher prepares the deny terms: trimmed, lower-cased,
// de-duplicated, blanks dropped. A term that is also on the allow list
// (same comparison the analyzer's allow list uses) is dropped, so a term
// in both lists is not redacted. Returns nil when no term remains; a nil
// matcher finds nothing.
func NewDenyListMatcher(deny, allow []string) *DenyListMatcher {
	if len(deny) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(allow))
	for _, a := range allow {
		allowed[strings.ToLower(strings.TrimSpace(a))] = struct{}{}
	}
	seen := make(map[string]struct{}, len(deny))
	m := &DenyListMatcher{}
	for _, raw := range deny {
		needle := strings.ToLower(strings.TrimSpace(raw))
		if needle == "" {
			continue
		}
		if _, dup := seen[needle]; dup {
			continue
		}
		seen[needle] = struct{}{}
		if _, ok := allowed[needle]; ok {
			continue
		}
		m.needles = append(m.needles, needle)
	}
	if len(m.needles) == 0 {
		return nil
	}
	return m
}

// Find returns DENY_LIST findings (score 1.0, recognizer DenyListScanner)
// for every occurrence of each term in text, byte offsets into text.
// Matching is case-insensitive (strings.ToLower on both sides) and by
// substring, overlapping occurrences included, on the text as a terminal
// shows it: ANSI escape sequences, nested ones too, are skipped, and a hit
// that spans one covers it. Occurrences of one term that overlap become one
// finding over their union, so memory follows the number of separate spans,
// not of hits; MergeDenyListFindings would have joined them into one span
// anyway. Occurrences that only touch stay separate findings.
func (d *DenyListMatcher) Find(text string) ([]analyzer.RecognizerResult, error) {
	if d == nil || text == "" {
		return nil, nil
	}
	view := text
	var chain OffsetChain // view offsets → text offsets, innermost first
	for pass := 0; strings.IndexByte(view, 0x1b) >= 0; pass++ {
		stripped, m := StripANSIMapped(view)
		if m == nil {
			break
		}
		if pass == maxANSIPasses {
			return nil, ErrDenyListNestedEscapes
		}
		chain = append(OffsetChain{m}, chain...)
		view = stripped
	}
	lower, lm := lowerMapped(view)
	chain = append(OffsetChain{lm}, chain...)

	var out []analyzer.RecognizerResult
	emit := func(runStart, runEnd int) error {
		d.hits++
		if d.hits > MaxDenyListHits {
			return ErrDenyListTooManyHits
		}
		start, end := chain.Span(runStart, runEnd)
		out = append(out, analyzer.RecognizerResult{
			Start:          start,
			End:            end,
			Score:          1.0,
			EntityType:     denyListEntity,
			RecognizerName: denyListRecognizer,
		})
		return nil
	}
	for _, needle := range d.needles {
		runStart, runEnd := -1, -1 // overlapping occurrences so far, in lower
		for from := 0; from < len(lower); {
			i := strings.Index(lower[from:], needle)
			if i < 0 {
				break
			}
			pos := from + i
			if runEnd > pos {
				runEnd = pos + len(needle) // overlaps the run: extend it
			} else {
				if runStart >= 0 {
					if err := emit(runStart, runEnd); err != nil {
						return nil, err
					}
				}
				runStart, runEnd = pos, pos+len(needle)
			}
			// Advance one byte, not len(needle): "aa" in "aaa" occurs at 0
			// AND 1, and skipping the second would leave its last byte
			// unredacted. A UTF-8 needle can only match at a rune start.
			from = pos + 1
		}
		if runStart >= 0 {
			if err := emit(runStart, runEnd); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// MergeDenyListFindings adds deny_list hits to findings (non-overlapping,
// as analyzer.Analyze returns them with RemoveConflicts) without ever
// shrinking what is covered:
//
//   - hits inside a single finding are absorbed: that finding stays, with
//     its own type;
//   - any other overlap (a hit straddling a finding's edge, a hit
//     containing findings, hits overlapping each other) becomes ONE
//     DENY_LIST span covering the union of everything that overlaps.
//
// Findings no hit touches are returned unchanged. The result is sorted by
// start. With no hits, findings is returned as is.
func MergeDenyListFindings(findings, hits []analyzer.RecognizerResult) []analyzer.RecognizerResult {
	if len(hits) == 0 {
		return findings
	}
	type span struct {
		r    analyzer.RecognizerResult
		deny bool
	}
	all := make([]span, 0, len(findings)+len(hits))
	for _, f := range findings {
		all = append(all, span{f, false})
	}
	for _, h := range hits {
		all = append(all, span{h, true})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].r.Start != all[j].r.Start {
			return all[i].r.Start < all[j].r.Start
		}
		return all[i].r.End > all[j].r.End
	})

	out := make([]analyzer.RecognizerResult, 0, len(findings)+1)
	for i := 0; i < len(all); {
		groupEnd := all[i].r.End
		j := i + 1
		for j < len(all) && all[j].r.Start < groupEnd {
			if all[j].r.End > groupEnd {
				groupEnd = all[j].r.End
			}
			j++
		}
		group := all[i:j]
		i = j

		var others []analyzer.RecognizerResult
		denies := 0
		for _, s := range group {
			if s.deny {
				denies++
			} else {
				others = append(others, s.r)
			}
		}
		switch {
		case denies == 0:
			out = append(out, others...)
		case len(group) == 1:
			out = append(out, group[0].r)
		case len(others) == 1 && others[0].Start == group[0].r.Start && others[0].End == groupEnd:
			// Every hit lies inside the one finding: keep the finding.
			out = append(out, others[0])
		default:
			out = append(out, analyzer.RecognizerResult{
				Start:          group[0].r.Start,
				End:            groupEnd,
				Score:          1.0,
				EntityType:     denyListEntity,
				RecognizerName: denyListRecognizer,
			})
		}
	}
	return out
}

// AnalyzeWithDenyList runs engine.Analyze with cfg's analyzer knobs and
// adds deny_list hits through deny (not through cfg.DenyList, which is
// ignored here) via MergeDenyListFindings. text must be the exact string
// whose offsets the caller wants.
func AnalyzeWithDenyList(ctx context.Context, engine *analyzer.AnalyzerEngine, text string, cfg analyzer.AnalysisConfig, deny *DenyListMatcher) ([]analyzer.RecognizerResult, error) {
	cfg.DenyList = nil
	findings, err := engine.Analyze(ctx, text, cfg)
	if err != nil {
		return nil, err
	}
	hits, err := deny.Find(text)
	if err != nil {
		return nil, err
	}
	return MergeDenyListFindings(findings, hits), nil
}
