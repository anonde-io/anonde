package recognizers

import "regexp"

// NewCAPostalCodeRecognizer detects Canadian postal codes. It emits the
// shared POSTAL_CODE type, not Presidio's CA_POSTAL_CODE (PLAN §2.3: the
// Presidio-compat layer keeps the alias).
//
// Format source: Canada Post, Addressing Guidelines, "Postal codes"
// (canadapost-postescanada.ca/cpc/en/support/articles/addressing-guidelines/postal-codes.page):
// six characters "ANA NAN", letters and digits alternating, a space after
// the third character. The first character names one of 18 geographic areas;
// its table lists only A B C E G H J K L M N P R S T V X Y, so the first
// letter is restricted to that set. The page does not restrict the other two
// letters, so any A-Z is accepted there (Presidio also excludes D F I O Q U;
// under the context gate the wider set costs no precision and cannot miss a
// real code). The province and territory symbols are Canada Post's
// two-letter symbols (AB BC MB NB NL NS NT NU ON PE QC SK YT).
//
// Gated: a format-only surface (PLAN §2.3). Two things open the gate:
//
//   - an upper-case province or territory symbol directly before the code,
//     the way every Canadian address line ends ("Toronto ON M5V 3L9"). That
//     anchor (intlaCAProvinceBefore) needs no keyword;
//   - a keyword nearby: "postal code", "code postal", a province name, ...
//
// The span is the code alone. The code is also accepted without its space
// ("M5V3L9"), and in lower case under a keyword when written with its space
// ("k1a 0b1"); a lower-case run without the space is too often a hex hash.
func NewCAPostalCodeRecognizer() *intlaRecognizer {
	const code = `\b[ABCEGHJ-NPRSTVXY]\d[A-Z] ?\d[A-Z]\d\b`
	return &intlaRecognizer{
		name:   "CAPostalCodeRecognizer",
		entity: "POSTAL_CODE",
		patterns: []intlaPattern{
			// Upper-case code right after a province symbol: the
			// address-line anchor, checked in code (intlaCAProvinceBefore).
			{
				re:           regexp.MustCompile(code),
				score:        intlaCAPostalAnchoredScore,
				contextScore: intlaCAPostalAnchoredScore,
				require:      intlaCAProvinceBefore,
			},
			// Code alone: needs a keyword. Upper case with or without the
			// space, any case only with it.
			{
				re:           regexp.MustCompile(code),
				contextScore: intlaCAPostalKeywordScore,
			},
			{
				re:           regexp.MustCompile(`(?i)\b[ABCEGHJ-NPRSTVXY]\d[A-Z] \d[A-Z]\d\b`),
				contextScore: intlaCAPostalKeywordScore,
			},
		},
		keywords: []string{
			"postal code", "postcode", "post code", "code postal", "zip",
			"código postal", "codigo postal", "postleitzahl", "codice postale",
			"canada", "canadian", "canadien", "canadienne", "canadá",
			"kanada", "kanadisch", "canadese", "canadiense",
			"ontario", "quebec", "québec", "british columbia", "colombie-britannique",
			"alberta", "manitoba", "saskatchewan", "nova scotia", "nouvelle-écosse",
			"new brunswick", "nouveau-brunswick", "newfoundland", "terre-neuve",
			"labrador", "prince edward island", "île-du-prince-édouard",
			"yukon", "northwest territories", "territoires du nord-ouest", "nunavut",
		},
		// German "PLZ" and Italian "CAP" (codice di avviamento postale)
		// count only in capitals: "cap" is an English word.
		acronyms:  []string{"PLZ", "CAP", "C.A.P."},
		normalize: intlaAlnumUpper,
		validate: func(s string) bool {
			// Re-check the shape after the case-insensitive regex: first
			// letter from Canada Post's area table, then digit/letter
			// alternation.
			if len(s) != 6 {
				return false
			}
			switch s[0] {
			case 'A', 'B', 'C', 'E', 'G', 'H', 'J', 'K', 'L', 'M', 'N', 'P', 'R', 'S', 'T', 'V', 'X', 'Y':
			default:
				return false
			}
			return intlaIsDigit(s[1]) && !intlaIsDigit(s[2]) && intlaIsDigit(s[3]) && !intlaIsDigit(s[4]) && intlaIsDigit(s[5])
		},
	}
}

// intlaCAProvinces are Canada Post's province and territory symbols.
var intlaCAProvinces = map[string]bool{
	"AB": true, "BC": true, "MB": true, "NB": true, "NL": true, "NS": true, "NT": true,
	"NU": true, "ON": true, "PE": true, "QC": true, "SK": true, "YT": true,
}

// intlaCAProvinceBefore reports whether the code at [s,e) directly follows
// an upper-case province symbol, an optional comma and one or two spaces
// ("Toronto ON M5V 3L9", "Montréal, QC, H2X 1Y4").
func intlaCAProvinceBefore(text string, s, _ int, _ string) bool {
	i, spaces := s, 0
	for i > 0 && text[i-1] == ' ' && spaces < 2 {
		i--
		spaces++
	}
	if spaces == 0 {
		return false
	}
	if i > 0 && text[i-1] == ',' {
		i--
	}
	if i < 2 || (i > 2 && intlaIsWordByte(text[i-3])) {
		return false
	}
	return intlaCAProvinces[text[i-2:i]]
}

// CA postal code scores, before the engine's context boost: POSTAL_CODE is
// a shared type, so other recognizers' POSTAL_CODE keywords ("zip",
// "address", "street", ... from USZipRecognizer under "en") can add 0.35.
// A wider finding a code could sit inside is guarded structurally instead:
// matches in e-mail addresses and URLs are dropped (intlaIsolated, Analyze).
// No street-address pattern's span includes the code, so address findings
// do not overlap it.
const (
	intlaCAPostalAnchoredScore = 0.7
	intlaCAPostalKeywordScore  = 0.6
)
