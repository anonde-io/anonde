package recognizers

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// KFZ-Kennzeichen (DE_KFZ)
// ---------------------------------------------------------------------------
//
// Source: FZV 2023 § 9 Abs. 1 (one to three letters for the district, then an
// Erkennungsnummer), Anlage 1 (one or two letters without Ä, Ö, Ü, then 1 to
// 9999), § 10 Abs. 1 ("H" suffix, historic), § 11 Abs. 2 ("E" suffix,
// electric). District codes may contain Ä, Ö, Ü ("TÜ"). Seasonal, export and
// special plates are not covered.
//
// Gating: context only, since the shape also fits all-caps phrases ("BMW X 5").
//
// After a capitalised word, DEAnomalyRecognizer reads "Erika Mustermann B-" as
// one PERSON span. A plate starting at "B" would overlap it from inside, so
// the span starts after the hyphen there. A run of only context words
// ("Kennzeichen B-XY 98E") keeps the full span. See deIDsKFZStart.

var deIDsKFZRE = regexp.MustCompile(`[A-ZÄÖÜ]{1,3}[ \-][A-Z]{1,2}[ \-][1-9][0-9]{0,3}[EH]?`)

var deIDsKFZContext = deIDsContext{
	words: []string{"kfz", "pkw", "lkw", "auto", "license plate", "licence plate", "number plate", "registration plate", "vehicle registration"},
	stems: []string{"kennzeichen", "nummernschild", "fahrzeug", "zulassung"},
}

// deIDsKFZNameTokenRE matches a trailing capitalised word plus space, the
// token shape of DEAnomalyRecognizer's name patterns.
var deIDsKFZNameTokenRE = regexp.MustCompile(`[A-ZÄÖÜ][a-zäöüß-]{1,30}[ \t]+$`)

// deIDsKFZStart returns where the plate starting at s should start: s, or just
// after the hyphen of a one-letter district that preceding capitalised words
// would pull into a PERSON span.
func deIDsKFZStart(text string, s int) int {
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
	return s + n + 1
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
	urls := deIDsURLs(text)
	// The trim only serves a PERSON finding; without PERSON requested the
	// plate keeps its full span.
	trim := q.requests("PERSON")
	for _, m := range deIDsKFZRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, urls, m[0], m[1]) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, m[0], m[1], deIDsKFZContext) {
			s := m[0]
			if trim {
				s = deIDsKFZStart(text, s)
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
		findQ:  deIDsFindKFZ,
	}
}

// ---------------------------------------------------------------------------
// Führerscheinnummer (DE_FUEHRERSCHEIN)
// ---------------------------------------------------------------------------
//
// Source: FeV Anlage 8 field 5 (Behördenschlüssel, sequence number, check
// digit, issue number). Layout and check digit come from the German Wikipedia
// article "Führerscheinnummer", citing the Bundesdruckerei Leitfaden (p. 24),
// which was not reachable:
//
//   - positions 1-4 Behördenschlüssel; 5-9 sequence (00000-ZZZZZ); 10 check
//     digit; 11 issue number.
//   - check digit: positions 1-9 weighted 9, 8, ..., 1 (A=10 ... Z=35),
//     modulo 11; a remainder of 10 is "X".
//
// Presidio expects two letters and eight digits, which that layout does not fit.
//
// Gating: context only, since the check digit has no primary source; it only
// sets the score. The token needs a letter and a digit, as all-digit tokens
// are mostly phone numbers or Steuer-IDs. Pre-2013 paper licences are not covered.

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

func deIDsFindFuehrerschein(text string) []deIDsSpan {
	var out []deIDsSpan
	urls := deIDsURLs(text)
	var lower string
	for _, m := range deIDsTokens(text, 11, 11) {
		s, e := m[0], m[1]
		if !deIDsIsolated(text, urls, s, e) {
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
