package config

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Issue is one problem found in a recognizer config file.
type Issue struct {
	// Line and Column are 1-based positions in the file. Zero when the
	// position is unknown (Column is often zero: the YAML decoder reports
	// lines only for type errors).
	Line   int
	Column int
	// Path locates the offending value, e.g. "recognizers[0].patterns[1].regex".
	// Empty for file-level problems.
	Path    string
	Message string
}

// String renders the issue without the file name: "3:12: path: message".
func (i Issue) String() string {
	var b strings.Builder
	if i.Line > 0 {
		b.WriteString(strconv.Itoa(i.Line))
		if i.Column > 0 {
			b.WriteString(":")
			b.WriteString(strconv.Itoa(i.Column))
		}
		b.WriteString(": ")
	}
	if i.Path != "" {
		b.WriteString(i.Path)
		b.WriteString(": ")
	}
	b.WriteString(i.Message)
	return b.String()
}

// Error is returned when a recognizer config file is invalid. It lists
// every issue found, so an operator can fix them in one pass.
type Error struct {
	// Source is the file path (or the name passed to ParseRecognizers).
	Source string
	Issues []Issue
}

// Error renders a summary line followed by one "source:line:col: ..."
// line per issue, the format editors and CI annotations understand.
func (e *Error) Error() string {
	var b strings.Builder
	noun := "problems"
	if len(e.Issues) == 1 {
		noun = "problem"
	}
	fmt.Fprintf(&b, "recognizer config %s is invalid (%d %s):", e.Source, len(e.Issues), noun)
	for _, is := range e.Issues {
		b.WriteString("\n\t")
		b.WriteString(e.Source)
		if is.Line > 0 {
			b.WriteString(":")
		} else {
			b.WriteString(": ")
		}
		b.WriteString(is.String())
	}
	return b.String()
}

// issues collects problems while a file is validated.
type issues []Issue

func (is *issues) add(n *yaml.Node, path, format string, args ...any) {
	i := Issue{Path: path, Message: fmt.Sprintf(format, args...)}
	if n != nil {
		i.Line, i.Column = n.Line, n.Column
	}
	*is = append(*is, i)
}

func (is issues) err(source string) error {
	if len(is) == 0 {
		return nil
	}
	sorted := make([]Issue, len(is))
	copy(sorted, is)
	// By position; issues without one (file-level notes) go last.
	sort.SliceStable(sorted, func(a, b int) bool {
		la, lb := sorted[a].Line, sorted[b].Line
		if (la == 0) != (lb == 0) {
			return lb == 0
		}
		if la != lb {
			return la < lb
		}
		return sorted[a].Column < sorted[b].Column
	})
	return &Error{Source: source, Issues: sorted}
}

var (
	// (?s): a quoted YAML value may span lines, and the rewrite below
	// must still apply so the value is not echoed.
	yamlLineRE     = regexp.MustCompile(`(?s)^(?:yaml: )?line (\d+): (.*)$`)
	unknownFieldRE = regexp.MustCompile(`^field (.+) not found in type config\.(\w+)$`)
	unmarshalRE    = regexp.MustCompile("(?s)^cannot unmarshal (!!\\w+)(?: `.*`)? into (\\S+)$")
	unknownAliasRE = regexp.MustCompile(`(?s)^unknown anchor .* referenced$`)
)

// yamlKindWords names YAML node tags. Type errors are rendered with these
// instead of the offending value, which may be a deny-list term (PII).
var yamlKindWords = map[string]string{
	"!!str":   "a string",
	"!!int":   "an integer",
	"!!float": "a number",
	"!!bool":  "a boolean",
	"!!null":  "an empty value",
	"!!seq":   "a list",
	"!!map":   "a mapping",
}

// goTypeWords names the decode targets in words an operator can act on.
var goTypeWords = map[string]string{
	"[]config.recognizerSpec": "a list of recognizers",
	"[]config.patternSpec":    "a list of patterns",
	"config.languageList":     "a list of language codes",
	"config.fileSpec":         "a mapping (the top level of the file)",
	"config.recognizerSpec":   "a recognizer (a mapping)",
	"config.patternSpec":      "a pattern (a mapping)",
	"[]string":                "a list of strings",
	"float64":                 "a number",
	"int":                     "an integer",
	"string":                  "a string",
}

// specKeys lists the YAML keys each spec type accepts, read from the
// struct tags so the error message can never drift from the decoder.
var specKeys = map[string][]string{
	"fileSpec":       yamlKeys(reflect.TypeOf(fileSpec{})),
	"recognizerSpec": yamlKeys(reflect.TypeOf(recognizerSpec{})),
	"patternSpec":    yamlKeys(reflect.TypeOf(patternSpec{})),
}

var specContext = map[string]string{
	"fileSpec":       "at the top level",
	"recognizerSpec": "in a recognizer",
	"patternSpec":    "in a pattern",
}

// presidioKeyHints explains keys that a Presidio recognizer file may carry
// but version 1 of this schema does not honour, keyed by spec type.
var presidioKeyHints = map[string]map[string]string{
	"fileSpec": {
		"supported_languages":    "languages are set per recognizer (supported_language), not for the whole file",
		"global_regex_flags":     "regexes always use Presidio's default flags (case-insensitive, multi-line, dot matches newline); switch a flag off inside the regex, e.g. (?-i)",
		"allow_list":             "global allow lists are not supported in version 1",
		"deny_list":              "global deny lists are not supported in version 1; give a recognizer a deny_list instead",
		"context_aware_enhancer": "context-enhancement tuning is not supported in version 1",
		"nlp_configuration":      "anonde has no NLP-engine configuration; NER is selected with ANALYZER_BACKEND",
	},
	"recognizerSpec": {
		"supported_entities": "a recognizer emits exactly one supported_entity; define one recognizer per entity",
		"enabled":            "remove the recognizer from the file instead; to turn a built-in off, list its name under disable",
		"class_name":         "only custom recognizers can be defined here; built-in recognizers are always on (turn one off with disable)",
		"country_code":       "country tags are not supported; recognizers run by language only",
		"score_thresholds":   "the score threshold is set per request (score_threshold), not per recognizer",
		"global_regex_flags": "regexes always use Presidio's default flags (case-insensitive, multi-line, dot matches newline); switch a flag off inside the regex, e.g. (?-i)",
	},
}

func yamlKeys(t reflect.Type) []string {
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("yaml")
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

// decodeIssues turns a yaml.v3 decode error into Issues, rewriting Go type
// names into words an operator can act on.
func decodeIssues(err error) issues {
	var msgs []string
	var te *yaml.TypeError
	if errors.As(err, &te) {
		msgs = te.Errors
	} else {
		msgs = []string{err.Error()}
	}
	var out issues
	for _, m := range msgs {
		is := Issue{Message: m}
		if sm := yamlLineRE.FindStringSubmatch(m); sm != nil {
			is.Line, _ = strconv.Atoi(sm[1])
			is.Message = sm[2]
		} else {
			is.Message = strings.TrimPrefix(m, "yaml: ")
		}
		if fm := unknownFieldRE.FindStringSubmatch(is.Message); fm != nil {
			key, spec := fm[1], fm[2]
			is.Message = fmt.Sprintf("unknown key %q %s (allowed: %s)", key, specContext[spec], strings.Join(specKeys[spec], ", "))
			if hint, ok := presidioKeyHints[spec][key]; ok {
				is.Message += "; " + hint
			}
		} else if um := unmarshalRE.FindStringSubmatch(is.Message); um != nil {
			got, ok := yamlKindWords[um[1]]
			if !ok {
				got = "a " + strings.TrimPrefix(um[1], "!!") + " value"
			}
			want, ok := goTypeWords[um[2]]
			if !ok {
				want = um[2]
			}
			is.Message = fmt.Sprintf("got %s, want %s", got, want)
		} else if unknownAliasRE.MatchString(is.Message) {
			// Do not echo the alias name: it is usually a value that
			// starts with *, e.g. a deny-list term.
			is.Message = "a value starts with * and YAML reads it as an alias; quote values that start with *, e.g. \"*\""
		} else if strings.Contains(is.Message, "did not find expected alphabetic or numeric character") {
			is.Message += " (a bare * starts a YAML alias; write \"*\" with quotes)"
		}
		out = append(out, is)
	}
	return out
}
