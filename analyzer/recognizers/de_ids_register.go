package recognizers

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Handelsregisternummer (DE_HANDELSREGISTER).
//
// Source: HRV § 3 (divisions A and B) and § 13 (number per division, with an
// Ortskennzeichen where a court keeps several districts).
//
// Cited as "HRA 12345" / "HRB 12345". One trailing " B" stays in the span
// (Berlin Ortskennzeichen, known from practice; the HRV does not spell it
// out); other suffixes are not matched. "HR B 12345" is not accepted since
// "HR B 123" also has the shape of a plate. An HRA entry can identify a
// natural person (Einzelkaufmann).
//
// Gating: the HRA/HRB prefix anchors the match and a context word must be
// near. The context list is broad since the anchor carries the precision.

var deIDsHandelsregisterRE = regexp.MustCompile(`HR[AB][ \-]?(?:Nr\.?:? ?)?\d{1,6}`)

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

func deIDsFindHandelsregister(text string) []deIDsSpan {
	var out []deIDsSpan
	urls := deIDsURLs(text)
	var lower string
	for _, m := range deIDsHandelsregisterRE.FindAllStringIndex(text, -1) {
		s, e := m[0], deIDsHandelsregisterEnd(text, m[1])
		if !deIDsIsolated(text, urls, s, e) {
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
