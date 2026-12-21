package presidiocompat

import (
	"fmt"
	"net/http"
	"strings"
)

// allowList is the request's allow_list. A finding whose matched text is
// allowed is dropped from the response.
type allowList struct {
	// exactTerms go to the engine's own allow list (AnalysisConfig.
	// AllowList), which runs before the engine resolves conflicts and
	// matches after the engine's text normalisation.
	exactTerms []string
	// exact is the same list keyed as the engine compares it (trimmed,
	// lower-cased), for ad-hoc findings, which the engine never sees.
	exact map[string]bool
	// re is the allow_list_match "regex" matcher: a search anywhere in the
	// finding's original text.
	re *pyRegex
}

// parseAllowList compiles allow_list under allow_list_match and
// regex_flags:
//
//   - "exact" (the default): the finding's text, trimmed, must equal an
//     entry case-insensitively (anonde's allow-list rule; Presidio's is
//     case-sensitive).
//   - "regex": the entries are joined with "|" into one regex, compiled
//     with regex_flags (default DOTALL|MULTILINE|IGNORECASE), and a
//     finding is allowed when the regex matches anywhere in its text
//     (Python's re.search). Empty entries are dropped first.
//
// Returns nil when nothing can be allowed.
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
	re, aerr := compileRequestRegex(strings.Join(kept, "|"), f, "allow_list", maxRegexSourceBytes)
	if aerr != nil {
		return nil, aerr
	}
	return &allowList{re: re}, nil
}

// isRegex reports whether the list is matched by regex, after the engine
// has run.
func (a *allowList) isRegex() bool { return a != nil && a.re != nil }

// engineTerms is what the engine's own allow list receives.
func (a *allowList) engineTerms() []string {
	if a == nil {
		return nil
	}
	return a.exactTerms
}

// allows reports whether a finding with this text is allowed.
func (a *allowList) allows(surface string, b *matchBudget) (bool, error) {
	if a == nil {
		return false, nil
	}
	if a.re != nil {
		return a.re.search(surface, b)
	}
	return a.exact[strings.ToLower(strings.TrimSpace(surface))], nil
}
