package recognizers

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// ibanRE matches uppercase IBANs (15-34 chars), unspaced or in print-format
// groups of four separated by a space or no-break space.
var ibanRE = regexp.MustCompile(
	`\b[A-Z]{2}\d{2}(?:[A-Z0-9]{11,30}|(?:[ \x{00A0}\x{202F}][A-Z0-9]{4}){2,7}(?:[ \x{00A0}\x{202F}][A-Z0-9]{1,4})?)\b`,
)

// ibanLooseRE also accepts lowercase and hyphens. Those shapes collide with
// licence keys and hashes, so loose matches must also have the registered
// length for their country.
var ibanLooseRE = regexp.MustCompile(
	`\b[A-Za-z]{2}\d{2}(?:[A-Za-z0-9]{11,30}|(?:[ \-\x{00A0}\x{202F}][A-Za-z0-9]{4}){2,7}(?:[ \-\x{00A0}\x{202F}][A-Za-z0-9]{1,4})?)\b`,
)

const (
	ibanMinLen = 15
	ibanMaxLen = 34
)

// ibanCountryLengths is from the SWIFT IBAN Registry, via Wikipedia's "IBAN
// formats by country" table (89 countries, retrieved 2026-12-05).
var ibanCountryLengths = map[string]int{
	"AD": 24, "AE": 23, "AL": 28, "AT": 20, "AZ": 28, "BA": 20, "BE": 16,
	"BG": 22, "BH": 22, "BI": 27, "BR": 29, "BY": 28, "CH": 21, "CR": 22,
	"CY": 28, "CZ": 24, "DE": 22, "DJ": 27, "DK": 18, "DO": 28, "EE": 20,
	"EG": 29, "ES": 24, "FI": 18, "FK": 18, "FO": 18, "FR": 27, "GB": 22,
	"GE": 22, "GI": 23, "GL": 18, "GR": 27, "GT": 28, "HN": 28, "HR": 21,
	"HU": 28, "IE": 22, "IL": 23, "IQ": 23, "IS": 26, "IT": 27, "JO": 30,
	"KW": 30, "KZ": 20, "LB": 28, "LC": 32, "LI": 21, "LT": 20, "LU": 20,
	"LV": 21, "LY": 25, "MC": 27, "MD": 24, "ME": 22, "MK": 19, "MN": 20,
	"MR": 27, "MT": 31, "MU": 30, "NI": 28, "NL": 18, "NO": 15, "OM": 23,
	"PK": 24, "PL": 28, "PS": 29, "PT": 25, "QA": 29, "RO": 24, "RS": 22,
	"RU": 33, "SA": 24, "SC": 31, "SD": 18, "SE": 24, "SI": 19, "SK": 24,
	"SM": 27, "SO": 23, "ST": 25, "SV": 28, "TL": 23, "TN": 24, "TR": 26,
	"UA": 29, "VA": 22, "VG": 24, "XK": 20, "YE": 30,
}

// IBANRecognizer detects IBAN_CODE entities with MOD-97 validation.
type IBANRecognizer struct{}

func NewIBANRecognizer() *IBANRecognizer { return &IBANRecognizer{} }

func (r *IBANRecognizer) Name() string                 { return "IBANRecognizer" }
func (r *IBANRecognizer) SupportedEntities() []string  { return []string{"IBAN_CODE"} }
func (r *IBANRecognizer) SupportedLanguages() []string { return []string{"*"} }

// ContextKeywords implements analyzer.ContextProvider.
func (r *IBANRecognizer) ContextKeywords() map[string][]string {
	return map[string][]string{
		"IBAN_CODE": {"iban", "bank", "account", "wire", "swift", "transfer", "bic"},
	}
}

func (r *IBANRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var results []analyzer.RecognizerResult
	emit := func(m []int, strict bool) {
		start, end, score, ok := resolveIBANSpan(text, m[0], m[1], strict)
		if !ok {
			return
		}
		results = append(results, analyzer.RecognizerResult{
			Start: start, End: end, Score: score,
			EntityType: "IBAN_CODE", RecognizerName: "IBANRecognizer",
		})
	}
	for _, m := range ibanRE.FindAllStringIndex(text, -1) {
		emit(m, false)
	}
	// Skip loose matches the canonical pass already covered.
	canonical := len(results)
	for _, m := range ibanLooseRE.FindAllStringIndex(text, -1) {
		if overlapsAnyResult(results[:canonical], m[0], m[1]) {
			continue
		}
		emit(m, true)
	}
	return results, nil
}

func overlapsAnyResult(rs []analyzer.RecognizerResult, start, end int) bool {
	for _, r := range rs {
		if start < r.End && r.Start < end {
			return true
		}
	}
	return false
}

// resolveIBANSpan returns the longest group-aligned prefix that validates,
// at 1.0. Otherwise a canonical match is emitted whole at 0.5 and a loose
// match is dropped.
func resolveIBANSpan(text string, start, end int, strict bool) (int, int, float64, bool) {
	match := text[start:end]
	ends := []int{len(match)}
	var seps []int
	for i, r := range match {
		if i > 0 && isIBANSeparator(r) {
			seps = append(seps, i)
		}
	}
	for i := len(seps) - 1; i >= 0; i-- {
		ends = append(ends, seps[i])
	}
	for _, e := range ends {
		candidate := normalizeIBAN(match[:e])
		if len(candidate) < ibanMinLen {
			break
		}
		if !validateIBAN(candidate) {
			continue
		}
		if strict && ibanCountryLengths[candidate[:2]] != len(candidate) {
			continue
		}
		return start, start + e, 1.0, true
	}
	if strict {
		return 0, 0, 0, false
	}
	n := len(normalizeIBAN(match))
	if n < ibanMinLen || n > ibanMaxLen {
		return 0, 0, 0, false
	}
	return start, end, 0.5, true
}

func isIBANSeparator(r rune) bool {
	return r == ' ' || r == '-' || r == '\u00A0' || r == '\u202F'
}

func normalizeIBAN(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case isIBANSeparator(r):
			continue
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - ('a' - 'A'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func validateIBAN(iban string) bool {
	if len(iban) < ibanMinLen || len(iban) > ibanMaxLen {
		return false
	}
	rearranged := iban[4:] + iban[:4]
	var numeric strings.Builder
	for _, ch := range rearranged {
		if ch >= '0' && ch <= '9' {
			numeric.WriteRune(ch)
		} else if ch >= 'A' && ch <= 'Z' {
			numeric.WriteString(fmt.Sprintf("%d", int(ch-'A')+10))
		} else {
			return false
		}
	}
	n := new(big.Int)
	n.SetString(numeric.String(), 10)
	mod := new(big.Int)
	mod.Mod(n, big.NewInt(97))
	return mod.Int64() == 1
}
