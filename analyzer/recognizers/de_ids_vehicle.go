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
// Source: Fahrzeug-Zulassungsverordnung 2023 (FZV).
//
//   - § 9 Abs. 1: Unterscheidungszeichen of one to three letters for the
//     administrative district, then an Erkennungsnummer.
//     https://www.gesetze-im-internet.de/fzv_2023/__9.html
//   - Anlage 1: the Erkennungsnummer is one or two letters (no Ä, Ö, Ü) and
//     a number from 1 to 9999 ("A 1 – A 999" ... "AA 1000 – AA 9999").
//     https://www.gesetze-im-internet.de/fzv_2023/anlage_1.html
//   - § 10 Abs. 1: "H" after the Erkennungsnummer for historic vehicles.
//   - § 11 Abs. 2: "E" after the Erkennungsnummer for electric vehicles.
//
// District codes may contain Ä, Ö, Ü ("TÜ", "LÖ"); the letters of the
// Erkennungsnummer may not. A space or hyphen separates the groups, as on
// paper ("M AB 1234", "M-AB 1234", "M-AB-1234"). Seasonal, export and
// special plates are not covered.
//
// Gating: context only. The shape also fits all-caps phrases ("BMW X 5",
// "ICD C 50").
//
// One-letter districts with a hyphen ("B-XY 98E") after a capitalised word:
// DEAnomalyRecognizer (de_anomaly.go) reads "Erika Mustermann B-" as one
// PERSON span, because "B-" fits its name-token pattern. A plate span starting
// at "B" would overlap that span from inside, and the conflict resolver would
// drop the whole PERSON span for the higher-scoring plate, leaving the name
// visible. In that position the span starts after the hyphen ("XY 98E"), so
// the two spans meet without overlapping. The exception is a run made only of
// context words ("Kennzeichen B-XY 98E"): no name to lose there, so the plate
// keeps its full span. See deIDsKFZStart.

var deIDsKFZRE = regexp.MustCompile(`[A-ZÄÖÜ]{1,3}[ \-][A-Z]{1,2}[ \-][1-9][0-9]{0,3}[EH]?`)

var deIDsKFZContext = deIDsContext{
	words: []string{"kfz", "pkw", "lkw", "auto", "license plate", "licence plate", "number plate", "registration plate", "vehicle registration"},
	stems: []string{"kennzeichen", "nummernschild", "fahrzeug", "zulassung"},
}

// deIDsKFZNameTokenRE matches a capitalised word plus horizontal space at the
// end of a string: the token shape of DEAnomalyRecognizer's name patterns.
var deIDsKFZNameTokenRE = regexp.MustCompile(`[A-ZÄÖÜ][a-zäöüß-]{1,30}[ \t]+$`)

// deIDsKFZStart returns where the plate text[s:e] should start: s, or just
// after the hyphen of a one-letter district that a preceding run of
// capitalised words would pull into a heuristic PERSON span.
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

// deIDsIsContextTerm reports whether word (lower-cased) is one of c's words
// or contains one of its stems.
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
	// The trim in deIDsKFZStart only serves a PERSON finding; when the
	// request names entity types without PERSON, no such finding exists and
	// the plate keeps its full span.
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
// Format only, so it needs a context word.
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
// Source: Fahrerlaubnis-Verordnung (FeV) Anlage 8, field 5: the licence
// number is built from the Behördenschlüssel of the licensing authority, a
// licence number that authority assigns in sequence, a check digit, and the
// number of the issue of the document.
// https://www.gesetze-im-internet.de/fev_2010/anlage_8.html
//
// Character layout and check digit come from a secondary source, the German
// Wikipedia article "Führerscheinnummer" (mirror
// https://dewiki.de/Lexikon/F%c3%bchrerscheinnummer), which cites the
// Bundesdruckerei's "Leitfaden zum Ausfüllen der Bestellunterlagen für die
// Herstellung eines Kartenführerscheins" (p. 24); the Leitfaden itself was
// not reachable:
//
//   - positions 1-4: Behördenschlüssel; 5-9: sequential number, 00000-ZZZZZ;
//     10: check digit; 11: issue number (1-9, then A, B, ...).
//   - check digit: positions 1-9 weighted 9, 8, ..., 1 (A=10 ... Z=35),
//     sum modulo 11; a remainder of 10 is written "X".
//
// Presidio's DeFuehrerscheinRecognizer expects two letters and eight digits,
// which the article's own sample layout does not fit.
//
// Gating: context only, because the check digit is not from a primary
// source. A passing check digit raises the score to deIDsScoreValidated; a
// failing one keeps the match at deIDsScoreSoft. The token must hold at least
// one letter and one digit: an all-digit eleven-character token is far more
// often a phone number or a Steuer-ID, and an all-letter one a word
// ("DEUTSCHLAND"). Pre-2013 paper licences used other numbers and are not
// covered.

var deIDsFuehrerscheinContext = deIDsContext{
	words: []string{"driving licence", "driving license", "driver's license", "driver license", "drivers license", "licence number", "license number", "feld 5"},
	stems: []string{"führerschein", "fuehrerschein", "fahrerlaubnis", "führerscheinnummer"},
}

// deIDsFuehrerscheinCheck returns the check character of the first nine
// characters of a licence number ('0'-'9' or 'X'), or 0 if one is invalid.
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
// (DE_FUEHRERSCHEIN). It needs a context word; the check digit only sets the
// score.
func NewDEFuehrerscheinRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEFuehrerscheinRecognizer",
		entity: "DE_FUEHRERSCHEIN",
		ctx:    deIDsFuehrerscheinContext,
		find:   deIDsFindFuehrerschein,
	}
}
