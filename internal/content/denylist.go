package content

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/textscan"
)

// Request deny lists are matched here, not via analyzer.AnalysisConfig.DenyList: that
// scanner reports offsets in a lower-cased copy (drifting after "ẞ", "İ") and its score-1.0
// hits make RemoveConflicts drop wider PERSON / URL / address spans, so a term would redact
// LESS. This matcher maps hits to exact offsets and MergeDenyListFindings only widens coverage.

const (
	// MaxDenyListHits caps deny_list findings per request so a one-letter term over a large body
	// cannot allocate a finding per byte. Overlapping occurrences of a term count once.
	MaxDenyListHits = 100_000
	// maxANSIPasses bounds nested ANSI unwrapping (each pass can expose a new sequence,
	// as in "\x1b[\x1b[1m1m"); deeper nesting is refused.
	maxANSIPasses = 8

	denyListEntity     = "DENY_LIST"
	denyListRecognizer = "DenyListScanner"
)

var (
	// ErrDenyListTooManyHits is returned when deny_list findings exceed MaxDenyListHits.
	ErrDenyListTooManyHits = fmt.Errorf("deny_list produced more than %d findings (overlapping matches of a term count once); use longer, more specific terms", MaxDenyListHits)
	// ErrDenyListNestedEscapes is returned when ANSI escapes nest too deeply to match through.
	ErrDenyListNestedEscapes = errors.New("deny_list: content nests ANSI escape sequences too deeply to match terms through them")
)

// DenyListMatcher finds deny_list terms. Build one per request: it counts hits across
// Find calls against MaxDenyListHits. Not safe for concurrent use.
type DenyListMatcher struct {
	needles []string
	hits    int
}

// NewDenyListMatcher normalizes the terms (trim, lower-case, de-dup, drop blanks) and drops
// any term also on the allow list. It returns nil when none remain; a nil matcher finds nothing.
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

// Find returns DENY_LIST findings (score 1.0, DenyListScanner) with byte offsets into text.
// Matching is case-insensitive substring on the text as a terminal shows it: ANSI escapes,
// nested too, are skipped and a hit spanning one covers it. Overlapping occurrences of a term
// merge into one finding over their union; touching ones stay separate.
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
	var err error
	for _, needle := range d.needles {
		// Find overlapping occurrences too: "aa" in "aaa" occurs at 0 and 1.
		textscan.OverlapRuns(lower, needle, func(start, end int) bool {
			err = emit(start, end)
			return err == nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MergeDenyListFindings adds deny_list hits to findings without shrinking coverage: a hit inside
// one finding is absorbed (the finding keeps its type); any other overlap becomes ONE DENY_LIST
// span over the union. Untouched findings are unchanged; the result is sorted by start.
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

// AnalyzeWithDenyList runs engine.Analyze with cfg's knobs and merges deny hits from deny
// (cfg.DenyList is ignored). text must be the exact string whose offsets the caller wants.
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
