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
// context-gated), a number that fails the check is still reported when a
// context word is near (score deIDsScoreSoft); one that passes is reported
// everywhere.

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
	for _, m := range deIDsVATRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, m[0], m[1]) {
			continue
		}
		digits := stripSeparators(text[m[0]+2 : m[1]])
		if len(digits) != 9 || !digitsOnly(digits) {
			continue
		}
		if deIDsISO7064Mod1110(digits[:8]) == int(digits[8]-'0') {
			out = append(out, deIDsSpan{m[0], m[1], deIDsScoreValidated})
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, m[0], m[1], deIDsVATContext) {
			out = append(out, deIDsSpan{m[0], m[1], deIDsScoreSoft})
		}
	}
	return out
}

// NewDEVATIDRecognizer detects the Umsatzsteuer-Identifikationsnummer
// (DE_VAT_ID). A passing check digit is enough; a failing one needs context.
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
// taxpayer moves; the lifelong Steuer-ID does not). Formats, per state, as
// tabulated by the BZSt (Steuernummer structure list, cited by
// https://de.wikipedia.org/wiki/Steuernummer, which this file used):
//
//   - state format with slashes: FF/BBB/UUUUP (2/3/5: BW, BE, HB, HH, NI,
//     RP, SL, SH), FFF/BBB/UUUUP (3/3/5: BY, BB, MV, SN, ST, TH, and HE as
//     0FF/BBB/UUUUP), FFF/BBBB/UUUP (3/4/4: NW).
//   - federal format, 12 digits: state prefix + Finanzamt + district + number.
//   - federal format for electronic filing (ELSTER), 13 digits: the 12-digit
//     form with a "0" inserted after the fourth digit.
//   - state prefixes of the federal formats: 10 SL, 11 BE, 21 SH, 22 HH,
//     23 NI, 24 HB, 26 HE, 27 RP, 28 BW, 3 BB/SN/ST, 4 MV/TH, 5 NW, 9 BY.
//
// The last digit P is a check digit whose algorithm differs by state and is
// not published in a source this file could reach, so it is not validated.
// Presidio's DeTaxNumberRecognizer expects the 13-digit form to start 01-16;
// that does not match the federal prefixes above.
//
// Gating: context only (no checksum). The 12- and 13-digit forms must carry
// a valid state prefix (and the inserted 0 for 13 digits). Grouping with
// spaces ("21 815 08150") is not accepted: it is the shape of a phone number
// and of the Steuer-ID's spaced groups.

var (
	deIDsTaxSlashRE   = regexp.MustCompile(`\d{2,3}/\d{3,4}/\d{4,5}`)
	deIDsTaxFederalRE = regexp.MustCompile(`\d{12,13}`)
)

var deIDsTaxNumberContext = deIDsContext{
	words: []string{"st-nr", "st.-nr", "st.nr", "stnr", "st nr", "tax number", "tax no", "tax ref"},
	stems: []string{"steuernummer", "steuer-nr", "steuernr", "steuer nr", "finanzamt"},
}

// deIDsTaxPrefixOK reports whether a federal-format Steuernummer starts with
// a state prefix.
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

// deIDsTaxSlashOK reports whether the slash groups are 2/3/5, 3/3/5 or 3/4/4.
func deIDsTaxSlashOK(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return false
	}
	shape := [3]int{len(parts[0]), len(parts[1]), len(parts[2])}
	return shape == [3]int{2, 3, 5} || shape == [3]int{3, 3, 5} || shape == [3]int{3, 4, 4}
}

func deIDsFindTaxNumber(text string) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	emit := func(s, e int) {
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, s, e, deIDsTaxNumberContext) {
			out = append(out, deIDsSpan{s, e, deIDsScoreContext})
		}
	}
	for _, m := range deIDsTaxSlashRE.FindAllStringIndex(text, -1) {
		if deIDsIsolated(text, m[0], m[1]) && deIDsTaxSlashOK(text[m[0]:m[1]]) {
			emit(m[0], m[1])
		}
	}
	for _, m := range deIDsTaxFederalRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, m[0], m[1]) {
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
