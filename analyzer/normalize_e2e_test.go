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
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/anonymizer"
)

// normSynthLuhn appends the Luhn check digit to payload.
func normSynthLuhn(payload string) string {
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

// normSynthIBAN builds an IBAN with valid ISO 13616 MOD-97 check digits.
func normSynthIBAN(country, bban string) string {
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

// normFullWidth maps printable ASCII to its full-width form (U+FF01..U+FF5E).
func normFullWidth(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x21 && r <= 0x7E {
			r += 0xFEE0
		}
		b.WriteRune(r)
	}
	return b.String()
}

// normJoinEvery inserts sep after every n characters of s.
func normJoinEvery(s string, n int, sep string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%n == 0 {
			b.WriteString(sep)
		}
		b.WriteRune(r)
	}
	return b.String()
}

var normOnlyTokens = regexp.MustCompile(`^(?:<[A-Z0-9_]+>)+$`)

var (
	normTestCard  = normSynthLuhn("400000123456789") // 16-digit Visa-shaped, Luhn-valid
	normTestIBAN  = normSynthIBAN("DE", "123456789876543210")
	normTestEmail = "jane.roe@example.com"
)

// normLeakCase is one probe input: prefix + pii + suffix, where pii is the
// original surface (invisible / full-width characters included) that must be
// covered in full by a finding of type want.
type normLeakCase struct {
	name   string
	prefix string
	pii    string
	suffix string
	want   string
}

func normLeakCases() []normLeakCase {
	return []normLeakCase{
		{"email zero-width space before @", "Contact: ", "jane.roe\u200B@example.com", " today.", "EMAIL_ADDRESS"},
		{"email full-width at sign", "Contact: ", "jane.roe\uFF20example.com", " today.", "EMAIL_ADDRESS"},
		{"card digits joined by ZWJ", "Card: ", normJoinEvery(normTestCard, 4, "\u200D"), " thanks", "CREDIT_CARD"},
		{"card in full-width digits", "Card: ", normFullWidth(normTestCard), " thanks", "CREDIT_CARD"},
		{"IBAN split by zero-width space", "IBAN: ", normJoinEvery(normTestIBAN, 4, "\u200B"), " bitte", "IBAN_CODE"},
		// Beyond the five probe inputs: a fully full-width e-mail, a card in
		// full-width digits joined by ZWJ (only caught because the ZWJ
		// neighbour test runs after folding), invisible characters next to
		// each other, and a soft hyphen / word joiner inside an IBAN.
		{"email all full-width", "Contact: ", normFullWidth(normTestEmail), " today.", "EMAIL_ADDRESS"},
		{"full-width card joined by ZWJ", "Card: ", normJoinEvery(normFullWidth(normTestCard), 4, "\u200D"), " thanks", "CREDIT_CARD"},
		{"card joined by ZWJ+ZWJ", "Card: ", normJoinEvery(normTestCard, 4, "\u200D\u200D"), " thanks", "CREDIT_CARD"},
		{"IBAN with soft hyphen and word joiner", "IBAN: ", normJoinEvery(normTestIBAN, 6, "\u00AD\u2060"), " bitte", "IBAN_CODE"},
	}
}

// probe mirrors the leak probe from 2026-12-21: default patterns-only
// engine, zero AnalysisConfig, keep results with score >= 0.5.
func normProbe(t *testing.T, text string, cfg analyzer.AnalysisConfig) []analyzer.RecognizerResult {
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
	for _, tc := range normLeakCases() {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.prefix + tc.pii + tc.suffix
			piiStart, piiEnd := len(tc.prefix), len(tc.prefix)+len(tc.pii)
			res := normProbe(t, text, analyzer.AnalysisConfig{})
			var covering *analyzer.RecognizerResult
			for i, r := range res {
				if r.EntityType == tc.want && r.Start <= piiStart && r.End >= piiEnd {
					covering = &res[i]
					break
				}
			}
			if covering == nil {
				t.Fatalf("no %s finding covering [%d,%d) %q; got %s", tc.want, piiStart, piiEnd, tc.pii, normDescribe(text, res))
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
	for _, tc := range normLeakCases() {
		for _, removeConflicts := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/removeConflicts=%v", tc.name, removeConflicts), func(t *testing.T) {
				text := tc.prefix + tc.pii + tc.suffix
				res := normProbe(t, text, analyzer.AnalysisConfig{RemoveConflicts: removeConflicts})
				out, err := anonde.DefaultAnonymizerEngine().Anonymize(text, res, anonymizer.AnonymizerConfig{})
				if err != nil {
					t.Fatalf("Anonymize: %v", err)
				}
				if !strings.HasPrefix(out.Text, tc.prefix) || !strings.HasSuffix(out.Text, tc.suffix) {
					t.Fatalf("surrounding text changed: %q", out.Text)
				}
				// Only replacement tokens may remain where the PII was. The
				// token's type is not pinned: another recognizer of the full
				// default registry may legitimately win the span.
				middle := out.Text[len(tc.prefix) : len(out.Text)-len(tc.suffix)]
				if !normOnlyTokens.MatchString(middle) {
					t.Fatalf("anonymized PII region = %q, want only <TYPE> tokens (full output %q)", middle, out.Text)
				}
			})
		}
	}
}

// TestNormalizeE2E_FullWidthPhoneLedBySymbol: a full-width phone number
// starts with "＋" or "（" after a space or a Han character, where the
// between-letters-or-digits rule keeps the symbol full-width and no phone
// pattern matches. Lead symbols fold before a digit and "）" after one
// (orchestrator-approved deviation from Presidio, 2026-12-21).
func TestNormalizeE2E_FullWidthPhoneLedBySymbol(t *testing.T) {
	cases := []struct {
		name, prefix, pii, suffix, lang string
	}{
		{"plus after space", "Call ", "\uFF0B\uFF14\uFF14 \uFF12\uFF10 \uFF17\uFF19\uFF14\uFF16 \uFF10\uFF19\uFF15\uFF18", " now", "en"},
		{"plus after Han colon", "电话：", "\uFF0B\uFF14\uFF14 \uFF12\uFF10 \uFF17\uFF19\uFF14\uFF16 \uFF10\uFF19\uFF15\uFF18", "。", "zh"},
		{"parenthesised area code", "Tel. ", "\uFF08\uFF10\uFF13\uFF10\uFF09 \uFF11\uFF12\uFF13\uFF14\uFF15\uFF16\uFF17", " bitte", "de"},
	}
	for _, tc := range cases {
		for _, removeConflicts := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/removeConflicts=%v", tc.name, removeConflicts), func(t *testing.T) {
				text := tc.prefix + tc.pii + tc.suffix
				res := normProbe(t, text, analyzer.AnalysisConfig{Language: tc.lang, RemoveConflicts: removeConflicts})
				start, end := len(tc.prefix), len(tc.prefix)+len(tc.pii)
				for _, r := range res {
					if r.EntityType == "PHONE_NUMBER" && r.Start == start && r.End == end {
						return
					}
				}
				t.Fatalf("no PHONE_NUMBER exactly over %+q: %s", tc.pii, normDescribe(text, res))
			})
		}
	}
}

// TestNormalizeE2E_LeadSymbolsInProseAreNotPhones: full-width brackets and
// colons before digits in Japanese prose fold, but must not turn notes,
// times, amounts or ratios into phone numbers.
func TestNormalizeE2E_LeadSymbolsInProseAreNotPhones(t *testing.T) {
	for _, text := range []string{
		"\uFF08注\uFF09\uFF11件のみ",
		"時刻\uFF1A\uFF11\uFF10\uFF1A\uFF13\uFF10に集合",
		"損益\uFF08\uFF11\uFF12\uFF13\uFF0C\uFF14\uFF15\uFF16\uFF09円",
		"第\uFF08\uFF11\uFF09項",
		"比率\u3000\uFF11\uFF1A\uFF12",
	} {
		for _, removeConflicts := range []bool{false, true} {
			res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text,
				analyzer.AnalysisConfig{Language: "ja", RemoveConflicts: removeConflicts})
			if err != nil {
				t.Fatal(err)
			}
			if normHasEntity(res, "PHONE_NUMBER") {
				t.Errorf("%+q (removeConflicts=%v): unexpected PHONE_NUMBER: %s", text, removeConflicts, normDescribe(text, res))
			}
		}
	}
}

// TestNormalizeE2E_DisabledKeepsOldBehaviour pins the opt-out: with
// DisableTextNormalization the five probe inputs are still missed exactly as
// before normalization existed (a regression guard for the flag, not a
// desirable outcome).
func TestNormalizeE2E_DisabledKeepsOldBehaviour(t *testing.T) {
	for _, tc := range normLeakCases()[:5] {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.prefix + tc.pii + tc.suffix
			for _, r := range normProbe(t, text, analyzer.AnalysisConfig{DisableTextNormalization: true}) {
				if r.EntityType == tc.want {
					t.Fatalf("normalization disabled but %s found: %s", tc.want, normDescribe(text, []analyzer.RecognizerResult{r}))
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
		"persian": {"من می\u200Cخواهم کتاب\u200Cها را به " + normTestEmail + " بفرستم. شماره کارت " + normTestCard + " است.", "fa"},
		"hindi":   {"कृपया क्\u200Dष क्\u200Cष देखें और " + normTestEmail + " पर लिखें। कार्ड " + normTestCard + " है।", "hi"},
		"emoji":   {"Family 👨\u200D👩\u200D👧 wrote to " + normTestEmail + ".", "en"},
	}
	for name, s := range samples {
		t.Run(name, func(t *testing.T) {
			for _, removeConflicts := range []bool{false, true} {
				on := normProbe(t, s.text, analyzer.AnalysisConfig{Language: s.lang, RemoveConflicts: removeConflicts})
				off := normProbe(t, s.text, analyzer.AnalysisConfig{Language: s.lang, RemoveConflicts: removeConflicts, DisableTextNormalization: true})
				if !reflect.DeepEqual(on, off) {
					t.Fatalf("findings changed by normalization\n on: %s\noff: %s", normDescribe(s.text, on), normDescribe(s.text, off))
				}
				found := false
				for _, r := range on {
					if r.EntityType == "EMAIL_ADDRESS" && s.text[r.Start:r.End] == normTestEmail {
						found = true
					}
				}
				if !found {
					t.Fatalf("sanity: e-mail not found in %s sample: %s", name, normDescribe(s.text, on))
				}
			}
		})
	}
}

// TestNormalizeE2E_RawPassKeepsBoundaryMatches: removing a zero-width space
// that separates a label from an ID glues them together ("IBANDE…"), which
// breaks the \b anchor the IBAN pattern needs. Pattern recognizers therefore
// also run on the un-normalized text, so nothing found before normalization
// is lost, with or without conflict resolution.
func TestNormalizeE2E_RawPassKeepsBoundaryMatches(t *testing.T) {
	text := "IBAN\u200B" + normTestIBAN + " bitte"
	for _, removeConflicts := range []bool{false, true} {
		off := normProbe(t, text, analyzer.AnalysisConfig{RemoveConflicts: removeConflicts, DisableTextNormalization: true})
		on := normProbe(t, text, analyzer.AnalysisConfig{RemoveConflicts: removeConflicts})
		for _, r := range off {
			if !normContainsSpan(on, r) {
				t.Errorf("removeConflicts=%v: finding lost by normalization: %s", removeConflicts, normDescribe(text, []analyzer.RecognizerResult{r}))
			}
		}
		if !normHasEntity(off, "IBAN_CODE") {
			t.Fatalf("sanity: un-normalized run should find the IBAN: %s", normDescribe(text, off))
		}
	}
}

// TestNormalizeE2E_ANSIComposition: ANSI stripping and normalization stack;
// offsets map through both back to the caller's text.
func TestNormalizeE2E_ANSIComposition(t *testing.T) {
	pii := "\x1b[1;31mjane.roe\u200B\x1b[0m\uFF20example.com"
	prefix, suffix := "\x1b[32mlog\x1b[0m mail=", "\x1b[0m end"
	text := prefix + pii + suffix
	res := normProbe(t, text, analyzer.AnalysisConfig{RemoveConflicts: true})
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
	t.Fatalf("no EMAIL_ADDRESS: %s", normDescribe(text, res))
}

// TestNormalizeE2E_AllowAndDenyListsAreNormalized: list terms are compared in
// the same normalized form as the text, so either spelling matches.
func TestNormalizeE2E_AllowAndDenyListsAreNormalized(t *testing.T) {
	text := "Contact: jane.roe\u200B@example.com about Projekt\uFF21\uFF22."
	res := normProbe(t, text, analyzer.AnalysisConfig{
		AllowList: []string{normFullWidth(normTestEmail)},
		DenyList:  []string{"projektab"},
	})
	if normHasEntity(res, "EMAIL_ADDRESS") {
		t.Errorf("allow-listed e-mail still reported: %s", normDescribe(text, res))
	}
	var deny *analyzer.RecognizerResult
	for i, r := range res {
		if r.EntityType == "DENY_LIST" {
			deny = &res[i]
		}
	}
	if deny == nil {
		t.Fatalf("deny-list term written with full-width letters not found: %s", normDescribe(text, res))
	}
	if got, want := text[deny.Start:deny.End], "Projekt\uFF21\uFF22"; got != want {
		t.Errorf("DENY_LIST span %q, want %q", got, want)
	}
}

// TestNormalizeE2E_DenyListEdgeSymbols: a deny-list term that starts or ends
// with a full-width symbol is normalized without the text around it, where
// the same symbol may fold. Both forms are tried, and the term must be
// redacted over its whole surface as it was before normalization existed.
func TestNormalizeE2E_DenyListEdgeSymbols(t *testing.T) {
	cases := []struct{ text, term string }{
		{"Order\uFF03\uFF11\uFF12\uFF13\uFF14\uFF15 shipped", "\uFF03\uFF11\uFF12\uFF13\uFF14\uFF15"},
		{"Ref\uFF1A\uFF21\uFF22\uFF0D\uFF11\uFF12\uFF13 ok", "\uFF21\uFF22\uFF0D"},
		{"Kunde \uFF03\uFF11\uFF12 offen", "\uFF03\uFF11\uFF12"},
		// "！" is not a lead symbol: kept after a space, folded after a letter.
		{"Kunde \uFF01\uFF11\uFF12 offen", "\uFF01\uFF11\uFF12"},
		{"Code\uFF01\uFF11\uFF12 offen", "\uFF01\uFF11\uFF12"},
	}
	for _, tc := range cases {
		for _, removeConflicts := range []bool{false, true} {
			res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), tc.text,
				analyzer.AnalysisConfig{DenyList: []string{tc.term}, RemoveConflicts: removeConflicts})
			if err != nil {
				t.Fatal(err)
			}
			i := strings.Index(tc.text, tc.term)
			found := false
			for _, r := range res {
				if r.EntityType == "DENY_LIST" && r.Start <= i && r.End >= i+len(tc.term) {
					found = true
				}
			}
			if !found {
				t.Errorf("%+q deny %+q (removeConflicts=%v): no DENY_LIST over the term: %s", tc.text, tc.term, removeConflicts, normDescribe(tc.text, res))
			}
		}
	}
}

// TestNormalizeE2E_ChecksumStillDecides: validation runs on the normalized
// value, so an invalid card or IBAN written with full-width or invisible
// characters scores exactly like its ASCII form.
func TestNormalizeE2E_ChecksumStillDecides(t *testing.T) {
	badCard := normTestCard[:15] + string('0'+(normTestCard[15]-'0'+1)%10)
	badIBAN := normTestIBAN[:2] + string('0'+(normTestIBAN[2]-'0'+1)%10) + normTestIBAN[3:]
	cases := []struct {
		name, ascii, obfuscated, entity string
	}{
		{"valid card full-width", normTestCard, normFullWidth(normTestCard), "CREDIT_CARD"},
		{"invalid card full-width", badCard, normFullWidth(badCard), "CREDIT_CARD"},
		{"invalid card ZWJ", badCard, normJoinEvery(badCard, 4, "\u200D"), "CREDIT_CARD"},
		{"valid IBAN ZWSP", normTestIBAN, normJoinEvery(normTestIBAN, 4, "\u200B"), "IBAN_CODE"},
		{"invalid IBAN ZWSP", badIBAN, normJoinEvery(badIBAN, 4, "\u200B"), "IBAN_CODE"},
	}
	best := func(text, pii, entity string) float64 {
		res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text, analyzer.AnalysisConfig{})
		if err != nil {
			t.Fatal(err)
		}
		i := strings.Index(text, pii)
		score := -1.0
		for _, r := range res {
			if r.EntityType == entity && r.Start <= i && r.End >= i+len(pii) && r.Score > score {
				score = r.Score
			}
		}
		return score
	}
	for _, tc := range cases {
		want := best("Nr: "+tc.ascii+" ok", tc.ascii, tc.entity)
		got := best("Nr: "+tc.obfuscated+" ok", tc.obfuscated, tc.entity)
		if got != want {
			t.Errorf("%s: score %.2f, ASCII form scores %.2f", tc.name, got, want)
		}
	}
	if s := best("Nr: "+badCard+" ok", badCard, "CREDIT_CARD"); s >= best("Nr: "+normTestCard+" ok", normTestCard, "CREDIT_CARD") {
		t.Fatalf("sanity: invalid card should score below the valid one (%.2f)", s)
	}
}

// normCoverage marks the bytes of text covered by findings.
func normCoverage(text string, res []analyzer.RecognizerResult) []bool {
	c := make([]bool, len(text))
	for _, r := range res {
		for i := r.Start; i < r.End && i < len(c); i++ {
			c[i] = true
		}
	}
	return c
}

// normANSI matches the escape sequences the analyzer strips.
var normANSI = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// normLostLetters returns the letters and digits that the run without
// normalization covers and the normalized run leaves in the clear. The
// parameters of ANSI escapes ("\x1b[1;32m") are not text and do not count:
// two findings that touch in the stripped text can leave an escape between
// them in the original.
func normLostLetters(text string, off, on []analyzer.RecognizerResult) string {
	cOff, cOn := normCoverage(text, off), normCoverage(text, on)
	for _, m := range normANSI.FindAllStringIndex(text, -1) {
		for i := m[0]; i < m[1]; i++ {
			cOff[i] = false
		}
	}
	var lost strings.Builder
	for i, r := range text {
		if (unicode.IsLetter(r) || unicode.IsDigit(r)) && cOff[i] && !cOn[i] {
			lost.WriteRune(r)
		}
	}
	return lost.String()
}

func normCheckNoOverlap(t *testing.T, text string, res []analyzer.RecognizerResult) {
	t.Helper()
	for i := 1; i < len(res); i++ {
		if res[i].Start < res[i-1].End {
			t.Fatalf("RemoveConflicts result overlaps: %s", normDescribe(text, res[i-1:i+1]))
		}
	}
}

// TestNormalizeE2E_NeverLosesCoverage: with conflict resolution on (the
// server's configuration) a wide finding on the normalized text can win a
// conflict and evict a narrower one; whatever the run without normalization
// redacted must still be covered. Inputs are the review repros.
func TestNormalizeE2E_NeverLosesCoverage(t *testing.T) {
	cases := []struct{ text, lang string }{
		{"Telefonnummer: 01493\u200B708.165-3352\n", "de"},
		{"Patient ID: X1502\u2062847583037\n", "en"},
		{"Filiale der ING-\u2060DiBa AG.", "de"},
	}
	for _, tc := range cases {
		for _, threshold := range []float64{0, 0.3, 0.5} {
			cfg := analyzer.AnalysisConfig{Language: tc.lang, RemoveConflicts: true, ScoreThreshold: threshold}
			on := normProbe(t, tc.text, cfg)
			cfg.DisableTextNormalization = true
			off := normProbe(t, tc.text, cfg)
			if lost := normLostLetters(tc.text, off, on); lost != "" {
				t.Errorf("%+q threshold %.1f: normalization leaves %q in the clear\n on: %s\noff: %s",
					tc.text, threshold, lost, normDescribe(tc.text, on), normDescribe(tc.text, off))
			}
			normCheckNoOverlap(t, tc.text, on)
		}
	}
}

// TestNormalizeE2E_NeverLosesCoverageRandom generalizes the test above over
// generated documents: PII-shaped fragments with invisible characters,
// full-width characters and ANSI codes mixed in.
func TestNormalizeE2E_NeverLosesCoverageRandom(t *testing.T) {
	fragments := []string{
		normTestEmail, normTestCard, "4000 0012 3456 7899", normTestIBAN, "+49 30 12345678", "030-12345678",
		"01493 708.165-3352", "14.03.2026", "2026-03-14", "10115 Berlin", "Hauptstr. 8", "Herr Müller",
		"Dr. Anna Schmidt", "192.168.1.20", "https://example.org/a?b=c", "Rechnung 4711", "ING-DiBa AG",
		"Patient ID: X1502", "847583037", "Kontakt:", "Telefon", "IBAN", " ", " ", ", ", ". ", "\n",
		"中文", "👩\u200D👩", "ب\u200Cا", "über",
	}
	noise := []string{"\u200B", "\u00AD", "\u2060", "\u2062", "\uFEFF", "\u200C", "\u200D", "\x1b[31m", "\x1b[0m"}
	rng := rand.New(rand.NewSource(20261221))
	eng := anonde.DefaultAnalyzerEngine()
	ctx := context.Background()
	docs := 1000
	if testing.Short() {
		docs = 50
	}
	for d := 0; d < docs; d++ {
		var b strings.Builder
		for n := rng.Intn(8) + 2; n > 0; n-- {
			frag := fragments[rng.Intn(len(fragments))]
			for _, r := range frag {
				if rng.Intn(6) == 0 {
					b.WriteString(noise[rng.Intn(len(noise))])
				}
				if r >= 0x21 && r <= 0x7E && rng.Intn(4) == 0 {
					r += 0xFEE0
				}
				b.WriteRune(r)
			}
		}
		text := b.String()
		lang := []string{"de", "en"}[rng.Intn(2)]
		for _, threshold := range []float64{0, 0.5} {
			cfg := analyzer.AnalysisConfig{Language: lang, RemoveConflicts: true, ScoreThreshold: threshold}
			on, err := eng.Analyze(ctx, text, cfg)
			if err != nil {
				t.Fatal(err)
			}
			cfg.DisableTextNormalization = true
			off, err := eng.Analyze(ctx, text, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if lost := normLostLetters(text, off, on); lost != "" {
				t.Fatalf("doc %d %+q threshold %.1f: normalization leaves %q in the clear\n on: %s\noff: %s",
					d, text, threshold, lost, normDescribe(text, on), normDescribe(text, off))
			}
			normCheckNoOverlap(t, text, on)
		}
	}
}

func normHasEntity(res []analyzer.RecognizerResult, entity string) bool {
	for _, r := range res {
		if r.EntityType == entity {
			return true
		}
	}
	return false
}

func normContainsSpan(res []analyzer.RecognizerResult, want analyzer.RecognizerResult) bool {
	for _, r := range res {
		if r.EntityType == want.EntityType && r.Start <= want.Start && r.End >= want.End {
			return true
		}
	}
	return false
}

func normDescribe(text string, res []analyzer.RecognizerResult) string {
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

// normBenchText builds roughly n bytes of mixed EN/DE/CJK prose with PII.
// dirty sprinkles soft hyphens, zero-width spaces, a ZWJ-joined card and a
// full-width e-mail into every paragraph, so normalization changes the text
// and the second pattern pass on the un-normalized text runs.
func normBenchText(n int, dirty bool) string {
	para := "Patient Herr Müller, geboren 14.03.1962, Hauptstr. 8, 10115 Berlin, Tel 030-12345678. " +
		"Please contact " + normTestEmail + " about invoice 4711 before Friday; the account is " + normTestIBAN + ". " +
		"中文测试，日本語のテキストも少し。 "
	if dirty {
		para = "Patient Herr Mül\u00ADler, geboren 14.03.1962, Haupt\u200Bstr. 8, 10115 Berlin, Tel 030\u200B-12345678. " +
			"Please contact " + normFullWidth(normTestEmail) + " about invoice \uFF14\uFF17\uFF11\uFF11 before Friday; card " +
			normJoinEvery(normTestCard, 4, "\u200D") + ". 中文测试，日本語のテキストも少し。 "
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
		doc := normBenchText(100<<10, text.dirty)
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
