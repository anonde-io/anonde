package recognizers

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// ---------------------------------------------------------------------------
// KFZ-Kennzeichen (DE_KFZ)
// ---------------------------------------------------------------------------
//
// Source: FZV 2023 § 9 Abs. 1, Anlage 1, § 10 Abs. 1 ("H"), § 11 Abs. 2 ("E").
// Seasonal, export and special plates are not covered. Context only, since the
// shape also fits all-caps phrases ("BMW X 5").
//
// After a capitalised word DEAnomalyRecognizer may read "Erika Mustermann B-" as
// a PERSON span; where it does, the plate span starts after the hyphen
// (deIDsKFZStart).

var deIDsKFZRE = regexp.MustCompile(`[A-ZÄÖÜ]{1,3}[ \x{00A0}\x{202F}\-][A-Z]{1,2}[ \x{00A0}\x{202F}\-][1-9][0-9]{0,3}[EH]?`)

var deIDsKFZContext = deIDsContext{
	words: []string{"kfz", "pkw", "lkw", "auto", "license plate", "licence plate", "number plate", "registration plate", "vehicle registration"},
	stems: []string{"kennzeichen", "nummernschild", "fahrzeug", "zulassung"},
}

// deIDsKFZNameTokenRE matches a trailing capitalised word plus space, the
// token shape of DEAnomalyRecognizer's name patterns.
var deIDsKFZNameTokenRE = regexp.MustCompile(`[A-ZÄÖÜ][a-zäöüß-]{1,30}[ \t]+$`)

// deIDsKFZStart returns where the plate starting at s should start: just after
// the hyphen of a one-letter district that a PERSON span of persons covers,
// unless only context words precede it (that PERSON span loses to the plate),
// else s.
func deIDsKFZStart(text string, s int, persons []analyzer.RecognizerResult) int {
	_, n := utf8.DecodeRuneInString(text[s:])
	if s+n >= len(text) || text[s+n] != '-' {
		return s
	}
	end := s
	allContext := true
	tokens := 0
	for tokens < 5 {
		lo := end - 64
		if lo < 0 {
			lo = 0
		}
		for lo > 0 && !utf8.RuneStart(text[lo]) {
			lo--
		}
		loc := deIDsKFZNameTokenRE.FindStringIndex(text[lo:end])
		if loc == nil {
			break
		}
		word := strings.TrimRight(text[lo+loc[0]:end], " \t")
		if !deIDsIsContextTerm(deIDsLower(word), deIDsKFZContext) {
			allContext = false
		}
		tokens++
		end = lo + loc[0]
	}
	if tokens == 0 || allContext {
		return s
	}
	for _, p := range persons {
		if p.Start < s && p.End >= s+n+1 {
			return s + n + 1
		}
	}
	return s
}

// deIDsIsContextTerm reports whether lower-case word is one of c's words or
// contains a stem.
func deIDsIsContextTerm(word string, c deIDsContext) bool {
	for _, w := range c.words {
		if word == w {
			return true
		}
	}
	for _, st := range c.stems {
		if strings.Contains(word, st) {
			return true
		}
	}
	return false
}

func deIDsFindKFZ(text string, q deIDsQuery) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	links := &linkSpans{text: text}
	// The trim only serves DEAnomalyRecognizer's PERSON finding, which runs on
	// German requests that ask for PERSON; otherwise the plate keeps its span.
	trim := entityRequested(q.entities, "PERSON") && q.language == "de"
	var persons []analyzer.RecognizerResult
	personsDone := false
	for _, m := range deIDsKFZRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, links, m[0], m[1]) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, m[0], m[1], deIDsKFZContext) {
			s := m[0]
			if trim {
				if !personsDone {
					persons, _ = NewDEAnomalyRecognizer().Analyze(context.Background(), text, nil, "de")
					personsDone = true
				}
				s = deIDsKFZStart(text, s, persons)
			}
			out = append(out, deIDsSpan{s, m[1], deIDsScoreContext})
		}
	}
	return out
}

// NewDEKFZRecognizer detects German vehicle registration plates (DE_KFZ).
func NewDEKFZRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEKFZRecognizer",
		entity: "DE_KFZ",
		ctx:    deIDsKFZContext,
		find:   deIDsFindKFZ,
	}
}

// ---------------------------------------------------------------------------
// Führerscheinnummer (DE_FUEHRERSCHEIN)
// ---------------------------------------------------------------------------
//
// Source: FeV Anlage 8 field 5; layout and check digit (weights 9..1, mod 11,
// "X" for 10) from German Wikipedia "Führerscheinnummer" citing the
// Bundesdruckerei Leitfaden, which was not reachable.
//
// Deviation: Presidio expects two letters and eight digits. Context only; the
// check digit only sets the score. Needs a letter and a digit (all-digit tokens
// are mostly phones or Steuer-IDs). Pre-2013 paper licences are not covered.

var deIDsFuehrerscheinContext = deIDsContext{
	words: []string{"driving licence", "driving license", "driver's license", "driver license", "drivers license", "licence number", "license number", "feld 5"},
	stems: []string{"führerschein", "fuehrerschein", "fahrerlaubnis", "führerscheinnummer"},
}

// deIDsFuehrerscheinCheck returns the check character ('0'-'9' or 'X') of the
// first nine characters of a licence number, or 0 if one is invalid.
func deIDsFuehrerscheinCheck(s string) byte {
	sum := 0
	for i := 0; i < 9; i++ {
		c := s[i]
		var v int
		switch {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'A' && c <= 'Z':
			v = int(c-'A') + 10
		default:
			return 0
		}
		sum += v * (9 - i)
	}
	r := sum % 11
	if r == 10 {
		return 'X'
	}
	return byte('0' + r)
}

func deIDsFindFuehrerschein(text string, _ deIDsQuery) []deIDsSpan {
	var out []deIDsSpan
	links := &linkSpans{text: text}
	var lower string
	for _, m := range deIDsTokens(text, 11, 11) {
		s, e := m[0], m[1]
		if !deIDsIsolated(text, links, s, e) {
			continue
		}
		if e < len(text) && text[e] == '<' {
			continue // machine-readable zone of a passport or ID card
		}
		tok := text[s:e]
		if c := tok[9]; !isASCIIDigit(c) && c != 'X' {
			continue
		}
		if !deIDsHasLetter(tok) || !deIDsHasDigit(tok) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if !deIDsHasContext(lower, s, e, deIDsFuehrerscheinContext) {
			continue
		}
		score := deIDsScoreSoft
		if deIDsFuehrerscheinCheck(tok) == tok[9] {
			score = deIDsScoreValidated
		}
		out = append(out, deIDsSpan{s, e, score})
	}
	return out
}

// NewDEFuehrerscheinRecognizer detects German driving licence numbers
// (DE_FUEHRERSCHEIN).
func NewDEFuehrerscheinRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEFuehrerscheinRecognizer",
		entity: "DE_FUEHRERSCHEIN",
		ctx:    deIDsFuehrerscheinContext,
		find:   deIDsFindFuehrerschein,
	}
}
