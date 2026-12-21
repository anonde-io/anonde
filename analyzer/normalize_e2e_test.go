package analyzer_test

// End-to-end tests for text normalization through the default patterns-only
// engine (anonde.DefaultAnalyzerEngine). They live in the external test
// package because the engine wiring (package anonde) imports analyzer.
//
// All identifiers are synthetic: the card number and the IBAN are generated
// from their checksums at test time, and the e-mail uses the reserved
// example.com domain.

import (
	"context"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/anonymizer"
)

// synthLuhn appends the Luhn check digit to payload.
func synthLuhn(payload string) string {
	sum := 0
	double := true // the digit left of the check digit is doubled
	for i := len(payload) - 1; i >= 0; i-- {
		d := int(payload[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return payload + string(rune('0'+(10-sum%10)%10))
}

// synthIBAN builds an IBAN with valid ISO 13616 MOD-97 check digits.
func synthIBAN(country, bban string) string {
	var digits strings.Builder
	for _, c := range bban + country + "00" {
		if c >= 'A' && c <= 'Z' {
			digits.WriteString(fmt.Sprint(int(c-'A') + 10))
		} else {
			digits.WriteRune(c)
		}
	}
	n, _ := new(big.Int).SetString(digits.String(), 10)
	check := 98 - new(big.Int).Mod(n, big.NewInt(97)).Int64()
	return fmt.Sprintf("%s%02d%s", country, check, bban)
}

// toFullWidth maps printable ASCII to its full-width form (U+FF01..U+FF5E).
func toFullWidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x21 && r <= 0x7E {
			r += 0xFEE0
		}
		b.WriteRune(r)
	}
	return b.String()
}

// joinEvery inserts sep after every n characters of s.
func joinEvery(s string, n int, sep string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%n == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	testCard  = synthLuhn("400000123456789") // 16-digit Visa-shaped, Luhn-valid
	testIBAN  = synthIBAN("DE", "123456789876543210")
	testEmail = "jane.roe@example.com"
)

// leakCase is one probe input: prefix + pii + suffix, where pii is the
// original surface (invisible / full-width characters included) that must be
// covered in full by a finding of type want.
type leakCase struct {
	name   string
	prefix string
	pii    string
	suffix string
	want   string
}

func leakCases() []leakCase {
	return []leakCase{
		{"email zero-width space before @", "Contact: ", "jane.roe\u200B@example.com", " today.", "EMAIL_ADDRESS"},
		{"email full-width at sign", "Contact: ", "jane.roe\uFF20example.com", " today.", "EMAIL_ADDRESS"},
		{"card digits joined by ZWJ", "Card: ", joinEvery(testCard, 4, "\u200D"), " thanks", "CREDIT_CARD"},
		{"card in full-width digits", "Card: ", toFullWidth(testCard), " thanks", "CREDIT_CARD"},
		{"IBAN split by zero-width space", "IBAN: ", joinEvery(testIBAN, 4, "\u200B"), " bitte", "IBAN_CODE"},
		// Beyond the five probe inputs: a fully full-width e-mail, a card in
		// full-width digits joined by ZWJ (only caught because the ZWJ
		// neighbour test runs after folding), invisible characters next to
		// each other, and a soft hyphen / word joiner inside an IBAN.
		{"email all full-width", "Contact: ", toFullWidth(testEmail), " today.", "EMAIL_ADDRESS"},
		{"full-width card joined by ZWJ", "Card: ", joinEvery(toFullWidth(testCard), 4, "\u200D"), " thanks", "CREDIT_CARD"},
		{"card joined by ZWJ+ZWJ", "Card: ", joinEvery(testCard, 4, "\u200D\u200D"), " thanks", "CREDIT_CARD"},
		{"IBAN with soft hyphen and word joiner", "IBAN: ", joinEvery(testIBAN, 6, "\u00AD\u2060"), " bitte", "IBAN_CODE"},
	}
}

// probe mirrors the leak probe from 2026-12-21: default patterns-only
// engine, zero AnalysisConfig, keep results with score >= 0.5.
func probe(t *testing.T, text string, cfg analyzer.AnalysisConfig) []analyzer.RecognizerResult {
	t.Helper()
	res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text, cfg)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	var out []analyzer.RecognizerResult
	for _, r := range res {
		if r.Score >= 0.5 {
			out = append(out, r)
		}
	}
	return out
}

func TestNormalizeE2E_LeakCasesDetectedWithFullSurface(t *testing.T) {
	for _, tc := range leakCases() {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.prefix + tc.pii + tc.suffix
			piiStart, piiEnd := len(tc.prefix), len(tc.prefix)+len(tc.pii)
			res := probe(t, text, analyzer.AnalysisConfig{})
			var covering *analyzer.RecognizerResult
			for i, r := range res {
				if r.EntityType == tc.want && r.Start <= piiStart && r.End >= piiEnd {
					covering = &res[i]
					break
				}
			}
			if covering == nil {
				t.Fatalf("no %s finding covering [%d,%d) %q; got %s", tc.want, piiStart, piiEnd, tc.pii, describe(text, res))
			}
			// The finding must not run into the surrounding words.
			if covering.Start != piiStart || covering.End != piiEnd {
				t.Errorf("%s span [%d,%d) %q, want exactly [%d,%d) %q",
					tc.want, covering.Start, covering.End, text[covering.Start:covering.End], piiStart, piiEnd, tc.pii)
			}
		})
	}
}

func TestNormalizeE2E_AnonymizeLeavesNoFragment(t *testing.T) {
	for _, tc := range leakCases() {
		for _, removeConflicts := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/removeConflicts=%v", tc.name, removeConflicts), func(t *testing.T) {
				text := tc.prefix + tc.pii + tc.suffix
				res := probe(t, text, analyzer.AnalysisConfig{RemoveConflicts: removeConflicts})
				out, err := anonde.DefaultAnonymizerEngine().Anonymize(text, res, anonymizer.AnonymizerConfig{})
				if err != nil {
					t.Fatalf("Anonymize: %v", err)
				}
				if !strings.HasPrefix(out.Text, tc.prefix) || !strings.HasSuffix(out.Text, tc.suffix) {
					t.Fatalf("surrounding text changed: %q", out.Text)
				}
				middle := out.Text[len(tc.prefix) : len(out.Text)-len(tc.suffix)]
				want := "<" + tc.want + ">"
				if middle != want {
					t.Fatalf("anonymized PII region = %q, want exactly %q (full output %q)", middle, want, out.Text)
				}
			})
		}
	}
}

// TestNormalizeE2E_DisabledKeepsOldBehaviour pins the opt-out: with
// DisableTextNormalization the five probe inputs are still missed exactly as
// before normalization existed (a regression guard for the flag, not a
// desirable outcome).
func TestNormalizeE2E_DisabledKeepsOldBehaviour(t *testing.T) {
	for _, tc := range leakCases()[:5] {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.prefix + tc.pii + tc.suffix
			for _, r := range probe(t, text, analyzer.AnalysisConfig{DisableTextNormalization: true}) {
				if r.EntityType == tc.want {
					t.Fatalf("normalization disabled but %s found: %s", tc.want, describe(text, []analyzer.RecognizerResult{r}))
				}
			}
		})
	}
}

// TestNormalizeE2E_JoinerScriptsUnchanged: Persian (ZWNJ) and Hindi (ZWJ /
// ZWNJ after a virama) spell words with joiners between non-ASCII letters.
// The normalizer must keep them, so findings are byte-identical to the
// un-normalized run.
func TestNormalizeE2E_JoinerScriptsUnchanged(t *testing.T) {
	samples := map[string]struct {
		text, lang string
	}{
		"persian": {"من می\u200Cخواهم کتاب\u200Cها را به " + testEmail + " بفرستم. شماره کارت " + testCard + " است.", "fa"},
		"hindi":   {"कृपया क्\u200Dष क्\u200Cष देखें और " + testEmail + " पर लिखें। कार्ड " + testCard + " है।", "hi"},
		"emoji":   {"Family 👨\u200D👩\u200D👧 wrote to " + testEmail + ".", "en"},
	}
	for name, s := range samples {
		t.Run(name, func(t *testing.T) {
			for _, removeConflicts := range []bool{false, true} {
				on := probe(t, s.text, analyzer.AnalysisConfig{Language: s.lang, RemoveConflicts: removeConflicts})
				off := probe(t, s.text, analyzer.AnalysisConfig{Language: s.lang, RemoveConflicts: removeConflicts, DisableTextNormalization: true})
				if !reflect.DeepEqual(on, off) {
					t.Fatalf("findings changed by normalization\n on: %s\noff: %s", describe(s.text, on), describe(s.text, off))
				}
				found := false
				for _, r := range on {
					if r.EntityType == "EMAIL_ADDRESS" && s.text[r.Start:r.End] == testEmail {
						found = true
					}
				}
				if !found {
					t.Fatalf("sanity: e-mail not found in %s sample: %s", name, describe(s.text, on))
				}
			}
		})
	}
}

// TestNormalizeE2E_RawPassKeepsBoundaryMatches: removing a zero-width space
// that separates a label from an ID glues them together ("IBANDE…"), which
// breaks the \b anchor the IBAN pattern needs. Pattern recognizers therefore
// also run on the un-normalized text, so nothing found before normalization
// is lost.
func TestNormalizeE2E_RawPassKeepsBoundaryMatches(t *testing.T) {
	text := "IBAN\u200B" + testIBAN + " bitte"
	off := probe(t, text, analyzer.AnalysisConfig{DisableTextNormalization: true})
	on := probe(t, text, analyzer.AnalysisConfig{})
	for _, r := range off {
		if !containsSpan(on, r) {
			t.Errorf("finding lost by normalization: %s", describe(text, []analyzer.RecognizerResult{r}))
		}
	}
	if !hasEntity(off, "IBAN_CODE") {
		t.Fatalf("sanity: un-normalized run should find the IBAN: %s", describe(text, off))
	}
}

// TestNormalizeE2E_ANSIComposition: ANSI stripping and normalization stack;
// offsets map through both back to the caller's text.
func TestNormalizeE2E_ANSIComposition(t *testing.T) {
	pii := "\x1b[1;31mjane.roe\u200B\x1b[0m\uFF20example.com"
	prefix, suffix := "\x1b[32mlog\x1b[0m mail=", "\x1b[0m end"
	text := prefix + pii + suffix
	res := probe(t, text, analyzer.AnalysisConfig{RemoveConflicts: true})
	for _, r := range res {
		if r.EntityType == "EMAIL_ADDRESS" {
			// The span starts at the first visible character of the address,
			// so the leading color code stays outside it.
			wantStart := len(prefix) + len("\x1b[1;31m")
			if r.Start != wantStart || r.End != len(prefix)+len(pii) {
				t.Fatalf("EMAIL span [%d,%d) %q, want [%d,%d)", r.Start, r.End, text[r.Start:r.End], wantStart, len(prefix)+len(pii))
			}
			return
		}
	}
	t.Fatalf("no EMAIL_ADDRESS: %s", describe(text, res))
}

// TestNormalizeE2E_AllowAndDenyListsAreNormalized: list terms are compared in
// the same normalized form as the text, so either spelling matches.
func TestNormalizeE2E_AllowAndDenyListsAreNormalized(t *testing.T) {
	text := "Contact: jane.roe\u200B@example.com about Projekt\uFF21\uFF22."
	res := probe(t, text, analyzer.AnalysisConfig{
		AllowList: []string{toFullWidth(testEmail)},
		DenyList:  []string{"projektab"},
	})
	if hasEntity(res, "EMAIL_ADDRESS") {
		t.Errorf("allow-listed e-mail still reported: %s", describe(text, res))
	}
	var deny *analyzer.RecognizerResult
	for i, r := range res {
		if r.EntityType == "DENY_LIST" {
			deny = &res[i]
		}
	}
	if deny == nil {
		t.Fatalf("deny-list term written with full-width letters not found: %s", describe(text, res))
	}
	if got, want := text[deny.Start:deny.End], "Projekt\uFF21\uFF22"; got != want {
		t.Errorf("DENY_LIST span %q, want %q", got, want)
	}
}

func hasEntity(res []analyzer.RecognizerResult, entity string) bool {
	for _, r := range res {
		if r.EntityType == entity {
			return true
		}
	}
	return false
}

func containsSpan(res []analyzer.RecognizerResult, want analyzer.RecognizerResult) bool {
	for _, r := range res {
		if r.EntityType == want.EntityType && r.Start <= want.Start && r.End >= want.End {
			return true
		}
	}
	return false
}

func describe(text string, res []analyzer.RecognizerResult) string {
	var b strings.Builder
	b.WriteString("[")
	for i, r := range res {
		if i > 0 {
			b.WriteString(", ")
		}
		surface := "<out of range>"
		if r.Start >= 0 && r.End <= len(text) && r.Start <= r.End {
			surface = text[r.Start:r.End]
		}
		fmt.Fprintf(&b, "%s(%s %.2f [%d,%d) %q)", r.EntityType, r.RecognizerName, r.Score, r.Start, r.End, surface)
	}
	b.WriteString("]")
	return b.String()
}

// analyzeBenchText builds roughly n bytes of mixed EN/DE/CJK prose with PII.
// dirty sprinkles soft hyphens, zero-width spaces, a ZWJ-joined card and a
// full-width e-mail into every paragraph, so normalization changes the text
// and the second pattern pass on the un-normalized text runs.
func analyzeBenchText(n int, dirty bool) string {
	para := "Patient Herr Müller, geboren 14.03.1962, Hauptstr. 8, 10115 Berlin, Tel 030-12345678. " +
		"Please contact " + testEmail + " about invoice 4711 before Friday; the account is " + testIBAN + ". " +
		"中文测试，日本語のテキストも少し。 "
	if dirty {
		para = "Patient Herr Mül\u00ADler, geboren 14.03.1962, Haupt\u200Bstr. 8, 10115 Berlin, Tel 030\u200B-12345678. " +
			"Please contact " + toFullWidth(testEmail) + " about invoice \uFF14\uFF17\uFF11\uFF11 before Friday; card " +
			joinEvery(testCard, 4, "\u200D") + ". 中文测试，日本語のテキストも少し。 "
	}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(para)
	}
	return b.String()
}

// BenchmarkAnalyzeNormalization reports the end-to-end cost of text
// normalization on ~100 KB through the default patterns-only engine. Compare
// normalization=on with normalization=off for the same text:
//   - clean: no character the normalizer touches; overhead is one byte scan.
//   - dirty: normalization rewrites the text; overhead is the rewrite, the
//     offset mapping and the second pattern pass on the un-normalized text.
func BenchmarkAnalyzeNormalization(b *testing.B) {
	eng := anonde.DefaultAnalyzerEngine()
	ctx := context.Background()
	for _, text := range []struct {
		name  string
		dirty bool
	}{{"clean", false}, {"dirty", true}} {
		doc := analyzeBenchText(100<<10, text.dirty)
		for _, mode := range []struct {
			name string
			off  bool
		}{{"off", true}, {"on", false}} {
			b.Run(fmt.Sprintf("%s-100KB/normalization=%s", text.name, mode.name), func(b *testing.B) {
				cfg := analyzer.AnalysisConfig{RemoveConflicts: true, DisableTextNormalization: mode.off}
				b.SetBytes(int64(len(doc)))
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if _, err := eng.Analyze(ctx, doc, cfg); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
