package presidiocompat

import (
	"fmt"
	"net/http"
	"strings"
)

// allowList is the request's allow_list: findings whose text matches are
// dropped.
type allowList struct {
	// exactTerms feed the engine's own allow list (AnalysisConfig.AllowList),
	// which runs before conflict resolution.
	exactTerms []string
	// exact is exactTerms keyed as the engine compares them (trimmed,
	// lower-cased), for ad-hoc findings the engine never sees.
	exact map[string]bool
	// re is the "regex" matcher, searched anywhere in the finding's text.
	re *pyRegex
}

// parseAllowList compiles allow_list under allow_list_match and regex_flags.
// "exact" (default): trimmed text equals an entry case-insensitively
// (Presidio's is case-sensitive). "regex": entries are joined with "|" and
// searched anywhere in the text (re.search), default flags
// DOTALL|MULTILINE|IGNORECASE. Returns nil when nothing can be allowed.
func parseAllowList(terms []string, match *string, flags *int, src *sourceBudget) (*allowList, *apiError) {
	mode := "exact"
	if match != nil {
		mode = *match
	}
	if mode != "exact" && mode != "regex" {
		return nil, newAPIError(http.StatusBadRequest, "allow_list_match must either be set to 'exact' or 'regex'.")
	}
	if len(terms) > maxListTerms {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("allow_list: at most %d entries", maxListTerms))
	}
	f := defaultRegexFlags
	if flags != nil {
		f = *flags
	}
	kept := make([]string, 0, len(terms))
	for _, t := range terms {
		if len(t) > maxTermBytes {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("allow_list: entry longer than %d bytes", maxTermBytes))
		}
		if mode == "regex" {
			if aerr := src.take(len(t)+1, "allow_list"); aerr != nil {
				return nil, aerr
			}
		}
		if t != "" {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	if mode == "exact" {
		al := &allowList{exactTerms: kept, exact: make(map[string]bool, len(kept))}
		for _, t := range kept {
			al.exact[strings.ToLower(strings.TrimSpace(t))] = true
		}
		return al, nil
	}
	re, aerr := compileAllowRegex(strings.Join(kept, "|"), f, "allow_list", maxRegexSourceBytes)
	if aerr != nil {
		return nil, aerr
	}
	return &allowList{re: re}, nil
}

func (a *allowList) isRegex() bool { return a != nil && a.re != nil }

func (a *allowList) engineTerms() []string {
	if a == nil {
		return nil
	}
	return a.exactTerms
}

func (a *allowList) allows(surface string, b *matchBudget) (bool, error) {
	if a == nil {
		return false, nil
	}
	if a.re != nil {
		return a.re.search(surface, b)
	}
	return a.exact[strings.ToLower(strings.TrimSpace(surface))], nil
}
