package recognizers

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Handelsregisternummer (DE_HANDELSREGISTER). Source: HRV § 3 and § 13.
//
// One trailing " B" stays in the span (Berlin Ortskennzeichen); "HR B 123" is
// not accepted since it also has the shape of a plate. Needs a context word.

var deIDsHandelsregisterRE = regexp.MustCompile(`HR[AB][ \x{00A0}\x{202F}\-]?(?:Nr\.?:?[ \x{00A0}\x{202F}]?)?\d{1,6}`)

// deIDsHandelsregisterEnd extends the number at text[:e] over a trailing " B"
// that is a token of its own, not the start of a word ("HRB 9876 Bonn").
func deIDsHandelsregisterEnd(text string, e int) int {
	if !strings.HasPrefix(text[e:], " B") {
		return e
	}
	if e+2 < len(text) {
		r, _ := utf8.DecodeRuneInString(text[e+2:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return e
		}
	}
	return e + 2
}

var deIDsHandelsregisterContext = deIDsContext{
	words: []string{
		"gmbh", "ag", "kg", "ug", "ohg", "kgaa", "se", "e.k", "e. k", "ek", "mbh", "sitz",
		"hr-nr", "commercial register", "trade register", "register court", "registry court", "companies register",
	},
	stems: []string{"handelsregister", "registergericht", "amtsgericht", "registernummer", "register-nr", "registerblatt", "eingetragen"},
}

func deIDsFindHandelsregister(text string, _ deIDsQuery) []deIDsSpan {
	var out []deIDsSpan
	links := &linkSpans{text: text}
	var lower string
	for _, m := range deIDsHandelsregisterRE.FindAllStringIndex(text, -1) {
		s, e := m[0], deIDsHandelsregisterEnd(text, m[1])
		if !deIDsIsolated(text, links, s, e) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, s, e, deIDsHandelsregisterContext) {
			out = append(out, deIDsSpan{s, e, deIDsScoreContext})
		}
	}
	return out
}

// NewDEHandelsregisterRecognizer detects commercial register numbers
// (DE_HANDELSREGISTER).
func NewDEHandelsregisterRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEHandelsregisterRecognizer",
		entity: "DE_HANDELSREGISTER",
		ctx:    deIDsHandelsregisterContext,
		find:   deIDsFindHandelsregister,
	}
}
