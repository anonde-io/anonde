package presidiocompat

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// allowList is the request's allow_list, compiled. A finding whose
// matched text is allowed is dropped from the response.
type allowList struct {
	exact map[string]bool // allow_list_match "exact": case-sensitive equality
	re    *regexp.Regexp  // allow_list_match "regex": a search anywhere in the match
}

// parseAllowList compiles allow_list under allow_list_match and
// regex_flags with Presidio's semantics:
//
//   - "exact" (the default): the finding's text must equal an entry,
//     case-sensitively.
//   - "regex": the entries are joined with "|" into one regex, compiled
//     with regex_flags (default DOTALL|MULTILINE|IGNORECASE), and a
//     finding is allowed when the regex matches anywhere in its text
//     (Python's re.search). Empty entries are dropped first.
//
// Returns nil when nothing can be allowed.
func parseAllowList(terms []string, match *string, flags *int) (*allowList, *apiError) {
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
	if mode == "exact" {
		if len(terms) == 0 {
			return nil, nil
		}
		al := &allowList{exact: make(map[string]bool, len(terms))}
		for _, t := range terms {
			if len(t) > maxTermBytes {
				return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("allow_list: entry longer than %d bytes", maxTermBytes))
			}
			al.exact[t] = true
		}
		return al, nil
	}
	kept := make([]string, 0, len(terms))
	for _, t := range terms {
		if len(t) > maxTermBytes {
			return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("allow_list: entry longer than %d bytes", maxTermBytes))
		}
		if t != "" {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		return nil, nil
	}
	expr := strings.Join(kept, "|")
	re, aerr := compileRequestRegex(expr, f, "allow_list", maxListTerms*(maxTermBytes+1))
	if aerr != nil {
		return nil, aerr
	}
	return &allowList{re: re}, nil
}

// allows reports whether the finding text word is allowed.
func (a *allowList) allows(word string) bool {
	if a == nil {
		return false
	}
	if a.re != nil {
		return a.re.MatchString(word)
	}
	return a.exact[word]
}
