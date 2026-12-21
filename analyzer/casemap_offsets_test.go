package analyzer

import (
	"context"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// Lower-casing can change a rune's UTF-8 length: "ẞ" (3 bytes) becomes "ß"
// (2), "İ" (2) becomes "i" (1), the Kelvin sign "K" (3) becomes "k" (1), "Ⱥ"
// (2) becomes "ⱥ" (3), and an invalid byte becomes the 3-byte U+FFFD. Code
// that lower-cases the text and then slices the copy with offsets from the
// original reads the wrong bytes. These tests pin the deny-list scanner and
// the context booster to the original text's offsets.

// Fixtures, each paired with the byte-length change strings.ToLower makes.
const (
	capitalSharpS  = "ẞ"      // U+1E9E -> U+00DF: 3 -> 2 bytes
	dottedCapitalI = "İ"      // U+0130 -> U+0069: 2 -> 1 byte
	kelvinSign     = "\u212A" // KELVIN SIGN -> "k": 3 -> 1 byte
	aWithStroke    = "Ⱥ"      // U+023A -> U+2C65: 2 -> 3 bytes
	invalidByte    = "\xff"   // -> U+FFFD: 1 -> 3 bytes
)

func TestCaseMapFixturesChangeLength(t *testing.T) {
	t.Parallel()
	for _, s := range []string{capitalSharpS, dottedCapitalI, kelvinSign, aWithStroke, invalidByte} {
		if len(strings.ToLower(s)) == len(s) {
			t.Fatalf("fixture %q no longer changes length when lower-cased", s)
		}
	}
}

func spansOf(text string, rs []RecognizerResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, text[r.Start:r.End])
	}
	sort.Strings(out)
	return out
}

func TestScanDenyList_ExactOffsetsAfterLengthChangingRunes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		deny []string
		want []string // the original surfaces the hits must cover, sorted
	}{
		{"sharp s before the hit (L2 repro)", "STRAẞE: Projekt STARFLEET startet", []string{"starfleet"}, []string{"STARFLEET"}},
		{"dotted I before the hit (L2 repro)", "İstanbul STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"Kelvin sign before the hit", "273 " + kelvinSign + " STARFLEET", []string{"Starfleet"}, []string{"STARFLEET"}},
		{"rune that grows before the hit", aWithStroke + aWithStroke + " STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"invalid byte before the hit", invalidByte + " STARFLEET", []string{"starfleet"}, []string{"STARFLEET"}},
		{"term with sharp s matches the capital", "HAUPTSTRAẞE 5", []string{"straße"}, []string{"STRAẞE"}},
		{"term with dotted I matches the capital", "Büro İstanbul, Filiale İSTANBUL", []string{"İstanbul"}, []string{"İSTANBUL", "İstanbul"}},
		{"several shifts, several hits", "ẞẞ STARFLEET İİ starfleet " + aWithStroke + " StarFleet", []string{"starfleet"}, []string{"STARFLEET", "StarFleet", "starfleet"}},
		{"plain ASCII is unchanged", "internal codename: STARFLEET goes here", []string{"STARFLEET"}, []string{"STARFLEET"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := scanDenyList(tc.text, tc.deny, nil)
			for _, r := range got {
				if r.Start < 0 || r.End > len(tc.text) || r.Start >= r.End {
					t.Fatalf("hit [%d:%d] out of range for %q", r.Start, r.End, tc.text)
				}
				if !utf8.ValidString(tc.text[r.Start:r.End]) && !strings.Contains(tc.text, invalidByte) {
					t.Fatalf("hit [%d:%d] cuts a rune in %q", r.Start, r.End, tc.text)
				}
				if r.EntityType != "DENY_LIST" || r.Score != 1.0 || r.RecognizerName != "DenyListScanner" {
					t.Fatalf("hit %+v: want DENY_LIST / 1.0 / DenyListScanner", r)
				}
			}
			if s := spansOf(tc.text, got); strings.Join(s, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("scanDenyList(%q, %q) covers %q, want %q", tc.text, tc.deny, s, tc.want)
			}
		})
	}
}

// Overlapping occurrences are all covered, as in internal/content's
// DenyListMatcher: "aa" occurs in "aaa" at 0 and at 1, and covering only the
// first would leave the last "a" in clear text. They are reported as one
// merged finding over both.
func TestScanDenyList_OverlappingOccurrences(t *testing.T) {
	t.Parallel()
	got := scanDenyList("x aaa y", []string{"aa"}, nil)
	if len(got) != 1 || got[0].Start != 2 || got[0].End != 5 {
		t.Fatalf("scanDenyList overlapping = %+v, want one finding [2:5]", got)
	}
	got = scanDenyList("ẞ ababab", []string{"BAB"}, nil)
	if s := spansOf("ẞ ababab", got); strings.Join(s, "|") != "babab" {
		t.Fatalf("overlapping after a shift = %q, want \"babab\"", s)
	}
}

// A term listed twice, or in two spellings with the same lower-case form,
// yields one hit per occurrence, not one per entry.
func TestScanDenyList_DuplicateTermsReportOnce(t *testing.T) {
	t.Parallel()
	got := scanDenyList("codename STARFLEET", []string{"starfleet", " STARFLEET ", "StarFleet"}, nil)
	if len(got) != 1 {
		t.Fatalf("got %d hits, want 1: %+v", len(got), got)
	}
}

// End to end through Analyze: the DENY_LIST finding the caller gets covers
// exactly the deny-listed word, also with text normalization on (the
// normalized and the shadow pass both use scanDenyList).
func TestAnalyze_DenyListExactOffsetsAfterSharpS(t *testing.T) {
	t.Parallel()
	engine := NewAnalyzerEngine(NewRecognizerRegistry())
	for _, text := range []string{
		"STRAẞE: Projekt STARFLEET startet",
		"İSTANBUL ŞUBESİ: Projekt STARFLEET startet",
		"STRAẞE\u200B: Projekt STARFLEET startet", // zero-width space: normalization changes the text
	} {
		for _, removeConflicts := range []bool{false, true} {
			out, err := engine.Analyze(context.Background(), text, AnalysisConfig{
				DenyList:        []string{"starfleet"},
				RemoveConflicts: removeConflicts,
			})
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			if s := spansOf(text, out); len(s) != 1 || s[0] != "STARFLEET" {
				t.Fatalf("Analyze(%q, removeConflicts=%v) covers %q, want [STARFLEET]", text, removeConflicts, s)
			}
		}
	}
}

// The offset map must agree with strings.ToLower byte for byte, and map
// every hit back to the runes that produced it, for every rune whose lower
// case changes length.
func TestLowerWithOffsets_AgreesWithToLower(t *testing.T) {
	t.Parallel()
	var shifting []rune
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if utf8.RuneLen(unicode.ToLower(r)) != utf8.RuneLen(r) {
			shifting = append(shifting, r)
		}
	}
	if len(shifting) == 0 {
		t.Fatal("found no rune whose lower case changes length")
	}
	for _, r := range shifting {
		src := "A" + string(r) + "b" + string(r) + string(r) + "C" + invalidByte + "d"
		lower, m := lowerWithOffsets(src)
		if lower != strings.ToLower(src) {
			t.Fatalf("U+%04X: lowerWithOffsets = %q, strings.ToLower = %q", r, lower, strings.ToLower(src))
		}
		// Each ASCII letter maps back to itself.
		for _, c := range []string{"a", "b", "c", "d"} {
			i := strings.Index(lower, c)
			s, e := m.span(i, i+1)
			if !strings.EqualFold(src[s:e], c) {
				t.Fatalf("U+%04X: %q at lower[%d] maps to src[%d:%d] = %q", r, c, i, s, e, src[s:e])
			}
		}
		// The lowered rune maps back to exactly the source rune.
		lr := string(unicode.ToLower(r))
		i := strings.Index(lower, lr)
		s, e := m.span(i, i+len(lr))
		if src[s:e] != string(r) {
			t.Fatalf("U+%04X: lowered rune maps to src[%d:%d] = %q", r, s, e, src[s:e])
		}
	}
}

// Context keywords right after a finding must still be seen when a rune
// before the finding shrinks on lower-casing, and keywords right before it
// when a rune grows.
func TestEnhanceWithContext_WindowsAlignedAfterLengthChangingRunes(t *testing.T) {
	t.Parallel()
	kws := map[string][]string{"US_SSN": {"ssn"}}
	cases := []struct {
		name, text, value string
	}{
		{"shrinking runes, keyword after", dottedCapitalI + dottedCapitalI + dottedCapitalI + dottedCapitalI + " 123456789 ssn", "123456789"},
		{"sharp s, keyword after", "STRAẞE GROẞE 123456789 ssn", "123456789"},
		{"Kelvin sign, keyword after", kelvinSign + kelvinSign + " 123456789 ssn", "123456789"},
		{"growing runes, keyword before", aWithStroke + aWithStroke + aWithStroke + aWithStroke + " ssn:123456789", "123456789"},
		{"invalid bytes, keyword before", invalidByte + invalidByte + " ssn:123456789", "123456789"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			i := strings.Index(tc.text, tc.value)
			res := []RecognizerResult{{Start: i, End: i + len(tc.value), Score: 0.5, EntityType: "US_SSN", RecognizerName: "x"}}
			out := EnhanceWithContext(tc.text, res, kws, DefaultContextEnhancement())
			if out[0].Score <= 0.5 {
				t.Fatalf("%q: keyword next to the finding not seen, score %.2f", tc.text, out[0].Score)
			}
		})
	}
}

// The reverse failure: a misaligned window can reach into the finding
// itself, so a finding that contains a keyword confirms itself. The window
// must exclude the finding exactly.
func TestEnhanceWithContext_ShiftedWindowNeverSelfConfirms(t *testing.T) {
	t.Parallel()
	kws := map[string][]string{"X": {"ssn"}}
	for _, text := range []string{
		// Runes that shrink before the finding move a window read from
		// the lower-cased copy right: the before-window takes in the
		// finding's head "ssn-".
		strings.Repeat(dottedCapitalI, 4) + " ssn-1234 ...",
		// Runes that grow move it left: the after-window takes in the
		// finding's tail "-ssn".
		strings.Repeat(aWithStroke, 4) + " 1234-ssn ...",
	} {
		value := strings.Fields(text)[1]
		i := strings.Index(text, value)
		res := []RecognizerResult{{Start: i, End: i + len(value), Score: 0.5, EntityType: "X", RecognizerName: "x"}}
		out := EnhanceWithContext(text, res, kws, DefaultContextEnhancement())
		if out[0].Score != 0.5 {
			t.Fatalf("%q: finding %q confirmed itself, score %.2f", text, value, out[0].Score)
		}
	}
}
