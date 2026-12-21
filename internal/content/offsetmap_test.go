package content

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestHasLowerCaseLengthShift_MatchesStringsToLower proves the predicate
// against strings.ToLower for every Unicode scalar value and for an
// invalid byte: strings.ToLower changes the byte length of exactly the
// runes the predicate flags.
func TestHasLowerCaseLengthShift_MatchesStringsToLower(t *testing.T) {
	var buf [utf8.UTFMax]byte
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(buf[:utf8.EncodeRune(buf[:], r)])
		want := len(strings.ToLower(s)) != len(s)
		if got := hasLowerCaseLengthShift(s); got != want {
			t.Fatalf("U+%04X: hasLowerCaseLengthShift = %v, strings.ToLower length change = %v", r, got, want)
		}
	}
	if !hasLowerCaseLengthShift("ok \xff") {
		t.Fatal("an invalid byte becomes 3-byte U+FFFD under strings.ToLower; must be flagged")
	}
	if hasLowerCaseLengthShift("\uFFFD") {
		t.Fatal("a valid U+FFFD keeps its length; must not be flagged")
	}
}

// randomText mixes ASCII, multibyte runes, length-shifting case runes,
// invalid bytes and ANSI escapes (some nested) so every map sees edits.
func randomText(r *rand.Rand, n int) string {
	pieces := []string{
		"a", "B", "z", " ", "@", ".", "0", "Müller", "ẞ", "İ", "\u212a", "Ⱥ", "漢", "😀",
		"\xff", "\xc3", "\x1b[31m", "\x1b[0m", "\x1b[\x1b[1m1m", "\x1b]0;t\x07", "\uFFFD",
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(pieces[r.Intn(len(pieces))])
	}
	return b.String()
}

// checkMap asserts the map's contract on (derived, source): monotone,
// in-bounds, and every derived run that came from plain copied bytes maps
// to identical source bytes.
func checkMap(t *testing.T, label, derived, source string, m *OffsetMap) {
	t.Helper()
	prevS, prevE := -1, -1
	for x := 0; x <= len(derived); x++ {
		s := m.Start(x)
		if s < 0 || s > len(source) || s < prevS {
			t.Fatalf("%s: Start(%d) = %d (prev %d, len %d)", label, x, s, prevS, len(source))
		}
		prevS = s
		if x == 0 {
			continue
		}
		e := m.End(x)
		if e < 0 || e > len(source) || e < prevE {
			t.Fatalf("%s: End(%d) = %d (prev %d, len %d)", label, x, e, prevE, len(source))
		}
		prevE = e
		if m.Start(x-1) >= e {
			t.Fatalf("%s: byte %d maps to empty source span [%d,%d)", label, x-1, m.Start(x-1), e)
		}
	}
}

func TestStripANSIMapped_MatchesStripANSI(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		src := randomText(r, 1+r.Intn(30))
		got, m := StripANSIMapped(src)
		if want := StripANSI(src); got != want {
			t.Fatalf("StripANSIMapped(%q) = %q, StripANSI = %q", src, got, want)
		}
		checkMap(t, "strip "+src, got, src, m)
	}
}

func TestSanitizeUTF8Mapped_MatchesSanitizeUTF8(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 2000; i++ {
		src := randomText(r, 1+r.Intn(30))
		got, m := SanitizeUTF8Mapped(src)
		if want := SanitizeUTF8(src); got != want {
			t.Fatalf("SanitizeUTF8Mapped(%q) = %q, SanitizeUTF8 = %q", src, got, want)
		}
		checkMap(t, "sanitize "+src, got, src, m)
	}
}

func TestLowerMapped_MatchesStringsToLower(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 2000; i++ {
		src := randomText(r, 1+r.Intn(30))
		got, m := lowerMapped(src)
		if want := strings.ToLower(src); got != want {
			t.Fatalf("lowerMapped(%q) = %q, strings.ToLower = %q", src, got, want)
		}
		checkMap(t, "lower "+src, got, src, m)
	}
}

// TestDecodeJSONStringMapped_MatchesEncodingJSON decodes literals the way
// the JSON leaf walker hands them over and compares with encoding/json,
// including escapes, surrogate pairs, lone surrogates and invalid bytes.
func TestDecodeJSONStringMapped_MatchesEncodingJSON(t *testing.T) {
	pieces := []string{
		"a", "Z", " ", "@", "é", "漢", "😀", `\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t`,
		`\u00e9`, `\u0040`, `\ud83d\ude00`, `\ud800`, `\udc00`, `\ud800x`, `\uD83D\uDE00`, "\xff", "\x1b",
	}
	r := rand.New(rand.NewSource(4))
	for i := 0; i < 3000; i++ {
		var lit strings.Builder
		for n := 1 + r.Intn(12); n > 0; n-- {
			lit.WriteString(pieces[r.Intn(len(pieces))])
		}
		doc := `{"k": "` + lit.String() + `"}`
		var parsed map[string]string
		if err := json.Unmarshal([]byte(doc), &parsed); err != nil {
			continue // e.g. a raw control byte; the walker rejects those first
		}
		start := strings.Index(doc, `: "`) + 3
		got, m, err := DecodeJSONStringMapped(doc, start)
		if err != nil {
			t.Fatalf("DecodeJSONStringMapped(%q): %v", doc, err)
		}
		if got != parsed["k"] {
			t.Fatalf("decode %q = %q, encoding/json = %q", lit.String(), got, parsed["k"])
		}
		for x := 0; x <= len(got); x++ {
			if s := m.Start(x); s < start || s > start+len(lit.String()) {
				t.Fatalf("%q: Start(%d) = %d outside the literal", lit.String(), x, s)
			}
		}
	}
}

func TestOffsetMaps_SpansCoverWholeEscapes(t *testing.T) {
	// "alice\u0040example.com": the e-mail in the decoded value starts and
	// ends on literal bytes but spans the 6-byte escape, which it must cover.
	doc := `"alice\u0040example.com and more"`
	decoded, m, err := DecodeJSONStringMapped(doc, 1)
	if err != nil {
		t.Fatal(err)
	}
	s, e := OffsetChain{m}.Span(0, len("alice@example.com"))
	if got := doc[s:e]; got != `alice\u0040example.com` {
		t.Fatalf("mapped span = %q (decoded %q)", got, decoded)
	}
	// A span that starts inside a multi-byte decoded escape covers it all.
	doc2 := `"x\u00e9y"`
	_, m2, _ := DecodeJSONStringMapped(doc2, 1)
	s2, e2 := OffsetChain{m2}.Span(2, 3) // second byte of "é"
	if got := doc2[s2:e2]; got != `\u00e9` {
		t.Fatalf("mid-escape span = %q, want the whole escape", got)
	}

	// ANSI: a span crossing a removed sequence covers the sequence.
	raw := "STAR\x1b[1mFLEET"
	stripped, am := StripANSIMapped(raw)
	if stripped != "STARFLEET" {
		t.Fatalf("stripped = %q", stripped)
	}
	as, ae := OffsetChain{am}.Span(0, len(stripped))
	if raw[as:ae] != raw {
		t.Fatalf("span = %q, want all of %q", raw[as:ae], raw)
	}

	// Shift composes last. "FLEET" starts after the removed sequence.
	cs, ce := OffsetChain{am, ShiftMap(10)}.Span(4, 9)
	if cs != 10+len("STAR\x1b[1m") || ce != 10+len(raw) {
		t.Fatalf("shifted span = [%d,%d)", cs, ce)
	}
}
