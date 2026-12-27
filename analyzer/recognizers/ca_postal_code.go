package recognizers

import "regexp"

// NewCAPostalCodeRecognizer detects Canadian postal codes as the shared
// POSTAL_CODE type (Presidio names it CA_POSTAL_CODE).
//
// Format: Canada Post Addressing Guidelines, "ANA NAN"; the first letter is
// limited to its area table (A B C E G H J K L M N P R S T V X Y). Other
// letters accept any A-Z (Presidio also excludes D F I O Q U).
//
// Gated: opens on an upper-case province symbol right before the code
// ("Toronto ON M5V 3L9") or a nearby keyword. Lower case needs the space,
// since a lower-case run without it is too often a hex hash.
func NewCAPostalCodeRecognizer() *intlaRecognizer {
	const code = `\b[ABCEGHJ-NPRSTVXY]\d[A-Z] ?\d[A-Z]\d\b`
	return &intlaRecognizer{
		name:   "CAPostalCodeRecognizer",
		entity: "POSTAL_CODE",
		patterns: []intlaPattern{
			{
				re:           regexp.MustCompile(code),
				score:        intlaCAPostalAnchoredScore,
				contextScore: intlaCAPostalAnchoredScore,
				require:      intlaCAProvinceBefore,
			},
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
		// Capitals only: "cap" is an English word.
		acronyms:  []string{"PLZ", "CAP", "C.A.P."},
		normalize: intlaAlnumUpper,
		validate: func(s string) bool {
			// Re-check the shape after the case-insensitive regex.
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

// intlaCAProvinceBefore reports whether the code at [s,e) follows an
// upper-case province symbol ("Toronto ON M5V 3L9", "Montréal, QC, H2X 1Y4").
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

// CA postal scores, before the engine's context boost. POSTAL_CODE is shared,
// so other recognizers' keywords (USZipRecognizer's "zip") add up to 0.35.
const (
	intlaCAPostalAnchoredScore = 0.7
	intlaCAPostalKeywordScore  = 0.6
)
