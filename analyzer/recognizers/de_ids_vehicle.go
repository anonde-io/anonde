package recognizers

import "regexp"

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

var deIDsKFZRE = regexp.MustCompile(`[A-ZÄÖÜ]{1,3}[ \-][A-Z]{1,2}[ \-][1-9][0-9]{0,3}[EH]?`)

var deIDsKFZContext = deIDsContext{
	words: []string{"kfz", "pkw", "lkw", "auto", "license plate", "licence plate", "number plate", "registration plate", "vehicle registration"},
	stems: []string{"kennzeichen", "nummernschild", "fahrzeug", "zulassung"},
}

func deIDsFindKFZ(text string) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	for _, m := range deIDsKFZRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, m[0], m[1]) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, m[0], m[1], deIDsKFZContext) {
			out = append(out, deIDsSpan{m[0], m[1], deIDsScoreContext})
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
		find:   deIDsFindKFZ,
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
	var lower string
	for _, m := range deIDsTokenRE.FindAllStringIndex(text, -1) {
		s, e := m[0], m[1]
		if e-s != 11 || !deIDsIsolated(text, s, e) {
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
