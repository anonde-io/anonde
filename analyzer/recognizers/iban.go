package recognizers

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// ibanRE matches IBANs (15-34 chars), unspaced or in print-format groups
// of four separated by spaces.
var ibanRE = regexp.MustCompile(
	`\b[A-Z]{2}\d{2}(?:[A-Z0-9]{11,30}|(?: [A-Z0-9]{4}){2,7}(?: [A-Z0-9]{1,4})?)\b`,
)

const (
	ibanMinLen = 15
	ibanMaxLen = 34
)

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
	for _, m := range ibanRE.FindAllStringIndex(text, -1) {
		start, end, score, ok := resolveIBANSpan(text, m[0], m[1])
		if !ok {
			continue
		}
		results = append(results, analyzer.RecognizerResult{
			Start: start, End: end, Score: score,
			EntityType: "IBAN_CODE", RecognizerName: "IBANRecognizer",
		})
	}
	return results, nil
}

// resolveIBANSpan returns the longest group-aligned prefix that passes
// MOD-97, at 1.0. Otherwise the whole match is emitted at 0.5.
func resolveIBANSpan(text string, start, end int) (int, int, float64, bool) {
	match := text[start:end]
	ends := []int{len(match)}
	for i := len(match) - 1; i > 0; i-- {
		if match[i] == ' ' {
			ends = append(ends, i)
		}
	}
	for _, e := range ends {
		candidate := strings.ReplaceAll(match[:e], " ", "")
		if len(candidate) < ibanMinLen {
			break
		}
		if validateIBAN(candidate) {
			return start, start + e, 1.0, true
		}
	}
	n := len(strings.ReplaceAll(match, " ", ""))
	if n < ibanMinLen || n > ibanMaxLen {
		return 0, 0, 0, false
	}
	return start, end, 0.5, true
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
