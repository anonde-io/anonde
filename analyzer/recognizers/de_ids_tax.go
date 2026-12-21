package recognizers

import (
	"regexp"
	"strings"
)

// German tax identifiers other than the Steuer-ID (DE_STEUER_ID, which
// de_steuer_id.go covers): the Umsatzsteuer-Identifikationsnummer and the
// Steuernummer.

// ---------------------------------------------------------------------------
// USt-IdNr. (DE_VAT_ID)
// ---------------------------------------------------------------------------
//
// Issued by the Bundeszentralamt für Steuern under § 27a Abs. 1 UStG
// (https://www.gesetze-im-internet.de/ustg_1980/__27a.html). Format "DE" plus
// nine digits, per the IHK München overview of EU VAT number formats
// (https://www.ihk-muenchen.de/ratgeber/steuern/umsatzsteuer/umsatzsteuer-identifikationsnummer/);
// the BZSt page itself was not reachable. Printed contiguous or grouped 3-3-3
// with spaces, dots or hyphens.
//
// Check digit: no BZSt or EU publication of one was found. The ninth digit
// is an ISO 7064 MOD 11,10 check digit over the first eight by community
// consensus (python-stdnum stdnum.de.vat, Presidio DeVatIdRecognizer), not by
// a normative source. Following plan rule §1.9 (no authoritative source →
// context-gated), every match needs a context word near; the check digit
// only sets the score (deIDsScoreValidated when it passes, deIDsScoreSoft
// when it fails).

var deIDsVATRE = regexp.MustCompile(`DE[ .\-]?\d{3}[ .\-]?\d{3}[ .\-]?\d{3}`)

var deIDsVATContext = deIDsContext{
	words: []string{"vat", "vat id", "vat-id", "vat no", "vat number", "vat reg", "vat registration", "mwst", "rechnung", "invoice", "umsatzsteuer-identifikationsnummer", "ust-idnr", "ust-id-nr", "ustidnr", "umsatzsteuer-id"},
	stems: []string{"umsatzsteuer", "ust-id", "ust.-id", "ustid", "ust-nr", "mehrwertsteuer"},
}

// deIDsISO7064Mod1110 returns the ISO 7064 MOD 11,10 check digit of the
// digit string s.
func deIDsISO7064Mod1110(s string) int {
	p := 10
	for i := 0; i < len(s); i++ {
		sum := (int(s[i]-'0') + p) % 10
		if sum == 0 {
			sum = 10
		}
		p = (2 * sum) % 11
	}
	return (11 - p) % 10
}

func deIDsFindVAT(text string) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	urls := deIDsURLs(text)
	for _, m := range deIDsVATRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, urls, m[0], m[1]) {
			continue
		}
		digits := stripSeparators(text[m[0]+2 : m[1]])
		if len(digits) != 9 || !digitsOnly(digits) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if !deIDsHasContext(lower, m[0], m[1], deIDsVATContext) {
			continue
		}
		score := deIDsScoreSoft
		if deIDsISO7064Mod1110(digits[:8]) == int(digits[8]-'0') {
			score = deIDsScoreValidated
		}
		out = append(out, deIDsSpan{m[0], m[1], score})
	}
	return out
}

// NewDEVATIDRecognizer detects the Umsatzsteuer-Identifikationsnummer
// (DE_VAT_ID). It needs a context word; the check digit only sets the score.
func NewDEVATIDRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEVATIDRecognizer",
		entity: "DE_VAT_ID",
		ctx:    deIDsVATContext,
		find:   deIDsFindVAT,
	}
}

// ---------------------------------------------------------------------------
// Steuernummer (DE_TAX_NUMBER)
// ---------------------------------------------------------------------------
//
// The Steuernummer is assigned by the local Finanzamt (it changes when the
// taxpayer moves; the lifelong Steuer-ID does not).
//
// Source: ELSTER interface specification "Prüfung der Steuer- und
// Steueridentifikationsnummer" (Bayerisches Landesamt für Steuern, Stand
// 16.11.2026), section 3 and table 4-1, which gives the format printed on
// tax assessments in every state:
// https://download.elster.de/download/schnittstellen/Pruefung_der_Steuer_und_Steueridentifikatsnummer.pdf
//
//   - FF/BBB/UUUUP (2/3/5): BE, HH, NI, RP, SH.
//   - FFF/BBB/UUUUP (3/3/5): BY, BB, MV, SL, SN, ST, TH.
//   - FFF/BBBB/UUUP (3/4/4): NW.
//   - FFBBB/UUUUP (5/5): BW.
//   - FF BBB UUUUP (2 3 5, spaces): HB; also SH before its EOSS switch, and
//     HE when the leading 0 is dropped, which the spec says is common.
//   - 0FF BBB UUUUP (3 3 5, spaces): HE.
//   - BBB/UUUUP (3/5): BY offices that leave out FFF (spec, notes to 4-1).
//   - FF/BBB/UUUU/P (2/3/4/1): RP before its EOSS switch (spec, page 13).
//   - ELSTER format, 13 digits: four-digit Bundesfinanzamtsnummer, "0",
//     district and number, check digit (FFFF0BBBUUUUP; NW FFFF0BBBBUUUP).
//     The Bundesfinanzamtsnummer starts with the state number: 10 SL, 11 BE,
//     21 SH, 22 HH, 23 NI, 24 HB, 26 HE, 27 RP, 28 BW, 3 BB/SN/ST, 4 MV/TH,
//     5 NW, 9 BY.
//   - unified federal format, 12 digits: the 13-digit form without the
//     inserted 0 (BZSt, "Erklärung Aufbau 12-stellige Steuernummer", as
//     cited by https://de.wikipedia.org/wiki/Steuernummer).
//
// The check digit P differs by state (spec section 6). It is not validated
// here, so every form needs a context word. Presidio's DeTaxNumberRecognizer
// expects the 13-digit form to start 01-16, which does not match the state
// numbers above.
//
// The spaced forms share their shape with phone numbers. They are skipped
// when a digit, ")", "+" or "/" comes before them (an area or country code,
// "+49 53 815 08158") or a digit group follows them, so the phone finding
// keeps the whole number.

var (
	deIDsTaxSlashRE   = regexp.MustCompile(`\d{2,5}(?:/\d{1,5}){1,3}`)
	deIDsTaxSpacedRE  = regexp.MustCompile(`\d{2,3} \d{3} \d{5}`)
	deIDsTaxFederalRE = regexp.MustCompile(`\d{12,13}`)
)

// deIDsTaxSlashShapes lists the group lengths of the slash formats.
var deIDsTaxSlashShapes = [][]int{
	{2, 3, 5}, {3, 3, 5}, {3, 4, 4}, {5, 5}, {3, 5}, {2, 3, 4, 1},
}

var deIDsTaxNumberContext = deIDsContext{
	words: []string{"st-nr", "st.-nr", "st.nr", "stnr", "st nr", "tax number", "tax no", "tax ref"},
	stems: []string{"steuernummer", "steuer-nr", "steuernr", "steuer nr", "finanzamt"},
}

// deIDsTaxPrefixOK reports whether a federal-format Steuernummer starts with
// a state number.
func deIDsTaxPrefixOK(s string) bool {
	switch s[0] {
	case '3', '4', '5', '9':
		return true
	case '1':
		return s[1] == '0' || s[1] == '1'
	case '2':
		return strings.IndexByte("1234678", s[1]) >= 0
	}
	return false
}

// deIDsTaxSlashOK reports whether the slash groups of s have one of the
// lengths in deIDsTaxSlashShapes.
func deIDsTaxSlashOK(s string) bool {
	parts := strings.Split(s, "/")
	for _, shape := range deIDsTaxSlashShapes {
		if len(shape) != len(parts) {
			continue
		}
		ok := true
		for i, p := range parts {
			if len(p) != shape[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// deIDsTaxSpacedFree reports whether the spaced form text[s:e] stands apart
// from a phone number: no digit, ")", "+" or "/" before it and no digit
// group after it, across spaces and tabs.
func deIDsTaxSpacedFree(text string, s, e int) bool {
	i := s
	for i > 0 && (text[i-1] == ' ' || text[i-1] == '\t') {
		i--
	}
	if i > 0 {
		switch c := text[i-1]; {
		case isASCIIDigit(c), c == ')', c == '+', c == '/':
			return false
		}
	}
	j := e
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	return j == e || j >= len(text) || !isASCIIDigit(text[j])
}

func deIDsFindTaxNumber(text string) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	urls := deIDsURLs(text)
	emit := func(s, e int) {
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, s, e, deIDsTaxNumberContext) {
			out = append(out, deIDsSpan{s, e, deIDsScoreContext})
		}
	}
	for _, m := range deIDsTaxSlashRE.FindAllStringIndex(text, -1) {
		if deIDsIsolated(text, urls, m[0], m[1]) && !deIDsAfterPhonePrefix(text, m[0]) &&
			deIDsTaxSlashOK(text[m[0]:m[1]]) {
			emit(m[0], m[1])
		}
	}
	for _, m := range deIDsTaxSpacedRE.FindAllStringIndex(text, -1) {
		if deIDsIsolated(text, urls, m[0], m[1]) && deIDsTaxSpacedFree(text, m[0], m[1]) {
			emit(m[0], m[1])
		}
	}
	for _, m := range deIDsTaxFederalRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, urls, m[0], m[1]) || deIDsAfterPhonePrefix(text, m[0]) {
			continue
		}
		v := text[m[0]:m[1]]
		if !deIDsTaxPrefixOK(v) || (len(v) == 13 && v[4] != '0') {
			continue
		}
		emit(m[0], m[1])
	}
	return out
}

// NewDETaxNumberRecognizer detects the Steuernummer (DE_TAX_NUMBER). Format
// only, so it needs a context word.
func NewDETaxNumberRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DETaxNumberRecognizer",
		entity: "DE_TAX_NUMBER",
		ctx:    deIDsTaxNumberContext,
		find:   deIDsFindTaxNumber,
	}
}
