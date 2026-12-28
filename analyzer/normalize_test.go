package analyzer

import (
	"context"
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestNormalizeText_Cases(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		// Removed always.
		{"zero-width space", "a\u200Bb", "ab"},
		{"soft hyphen", "Tele\u00ADfon", "Telefon"},
		{"word joiner", "12\u206034", "1234"},
		{"invisible math operators", "1\u20612\u20623\u20634\u20645", "12345"},
		{"byte order mark", "\uFEFFhello", "hello"},
		{"only invisibles", "\u200B\u00AD\uFEFF", ""},
		// Full-width letters and digits fold always.
		{"full-width digits", "\uFF14\uFF10\uFF10\uFF10", "4000"},
		{"full-width letters", "\uFF4A\uFF41\uFF4E\uFF45 \uFF24\uFF25", "jane DE"},
		{"full-width digit next to Han", "\u7B2C\uFF13\u53F7", "\u7B2C3\u53F7"},
		// Full-width symbols fold only between letters or digits.
		{"at sign in e-mail", "jane\uFF20example\uFF0Ecom", "jane@example.com"},
		{"symbol run", "a\uFF20\uFF20b", "a@@b"},
		{"symbol between full-width alnum", "\uFF41\uFF20\uFF42", "a@b"},
		{"label colon", "Tel\uFF1A030", "Tel:030"},
		{"lead symbol at start", "\uFF20b", "@b"},
		{"symbol at end", "b\uFF20", "b\uFF20"},
		{"non-lead symbol at start", "\uFF01b", "\uFF01b"},
		// Lead symbols fold before a letter or digit, whatever precedes.
		{"plus after space", "Call \uFF0B\uFF14\uFF14 \uFF12\uFF10", "Call +44 20"},
		{"plus after Han colon", "电话\uFF1A\uFF0B\uFF14\uFF14", "电话\uFF1A+44"},
		{"parenthesised area code", "Tel. \uFF08\uFF10\uFF13\uFF10\uFF09 \uFF11\uFF12", "Tel. (030) 12"},
		{"closing paren after Han", "\uFF08注\uFF09 1", "\uFF08注\uFF09 1"},
		{"closing paren first of a run", "a\uFF09\uFF0C b", "a)\uFF0C b"},
		{"non-paren symbol after alnum", "a\uFF0C b", "a\uFF0C b"},
		{"only the last symbol of a run leads", "\uFF0B\uFF08\uFF10", "\uFF0B(0"},
		{"lead symbol after Han", "中\uFF20b", "中@b"},
		{"joiner then lead symbol after Han", "中\u200D\uFF20b", "中\u200D@b"},
		{"invisible between lead symbol and digit", "x \uFF0B\u200B\uFF11", "x +1"},
		{"non-lead symbol before digit", "中\uFF0C\uFF11", "中\uFF0C1"},
		{"symbol before space", "b\uFF0C c", "b\uFF0C c"},
		{"invisible inside symbol run", "a\uFF20\u200B\uFF0Eb", "a@.b"},
		{"invisible before symbol", "a\u200B\uFF20b", "a@b"},
		// Joiners: removed only between ASCII (after folding).
		{"ZWJ between digits", "1\u200D2", "12"},
		{"ZWNJ between letters", "a\u200Cb", "ab"},
		{"stacked joiners", "1\u200D\u200D\u200C2", "12"},
		{"joiner and ZWSP", "1\u200D\u200B2", "12"},
		{"ZWJ between full-width digits", "\uFF11\u200D\uFF12", "12"},
		{"ZWJ before folding symbol", "a\u200D\uFF20b", "a@b"},
		{"ZWJ after folding symbol", "a\uFF20\u200Db", "a@b"},
		{"ZWJ between ASCII and space", "1 \u200D2", "1 2"},
		// Edges: a joiner with a missing neighbour is kept; an adjacent removed
		// character still goes.
		{"joiner at start", "\u200D1\u200B", "\u200D1"},
		{"joiner at end", "1\u200D", "1\u200D"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeText(tc.in)
			if got.text != tc.want {
				t.Fatalf("normalizeText(%+q) = %+q, want %+q", tc.in, got.text, tc.want)
			}
			if got.changed != (tc.in != tc.want) {
				t.Fatalf("changed = %v for %+q -> %+q", got.changed, tc.in, got.text)
			}
			checkAlignment(t, tc.in, got)
		})
	}
}

// TestNormalizeText_Unchanged covers text the normalizer must leave alone.
func TestNormalizeText_Unchanged(t *testing.T) {
	cases := map[string]string{
		"ascii":                  "Patient Herr Müller, Tel 030-1234567",
		"persian ZWNJ":           "من می\u200Cخواهم کتاب\u200Cها",
		"hindi ZWJ after virama": "क्\u200Dष और क्\u200Cष",
		"emoji ZWJ sequence":     "👨\u200D👩\u200D👧",
		"ZWJ ASCII to Arabic":    "a\u200Dب",
		"ZWJ Arabic to ASCII":    "ب\u200Ca",
		"full-width punctuation": "中文，测试。（注）",
		"lead symbol before Han": "\uFF08注\uFF09",
		"symbol before space":    "a\uFF0B b",
		"no NFKC":                "①²ﬁ",
		"half-width katakana":    "ｱｲｳ",
		"beyond U+FF5E":          "｟｠",
		"ideographic space":      "a\u3000b",
		"lone joiner":            "\u200D",
		"invalid utf-8":          "\xEF\xBC\xff\xE2\x80",
		"empty":                  "",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got := normalizeText(in)
			if got.changed || got.text != in || got.runs != nil {
				t.Fatalf("normalizeText(%+q) changed it: %+q (changed=%v, %d runs)", in, got.text, got.changed, len(got.runs))
			}
		})
	}
}

func TestNormalizeText_InvalidUTF8NextToInvisible(t *testing.T) {
	in := "\xff\u200B\xfe"
	got := normalizeText(in)
	if got.text != "\xff\xfe" {
		t.Fatalf("got %+q", got.text)
	}
	checkAlignment(t, in, got)
}

// refLeadSymbols spells out isLeadSymbol independently.
const refLeadSymbols = "＋（）－．／＃＠＿："

// refNormalize is a quadratic reference for normalizeText that looks up
// neighbours directly instead of walking clusters. It returns the normalized
// text and the source byte range of every normalized byte.
func refNormalize(src string) (text string, starts, ends []int) {
	type rr struct {
		r         rune
		pos, size int
		class     normClass
	}
	var rs []rr
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRuneInString(src[i:])
		rs = append(rs, rr{r, i, size, classifyNormRune(r)})
		i += size
	}
	visible := func(k int) bool { return rs[k].class != ncRemove && rs[k].class != ncJoiner }
	alnum := func(k int) bool {
		return rs[k].class == ncFullAlnum || rs[k].r < 0x80 && isASCIIAlnum(rs[k].r)
	}
	// symbolFolds: walk out of the symbol run to the visible neighbours.
	symbolFolds := func(k int) bool {
		l := k - 1
		for l >= 0 && (!visible(l) || rs[l].class == ncFullSymbol) {
			l--
		}
		r := k + 1
		for r < len(rs) && (!visible(r) || rs[r].class == ncFullSymbol) {
			r++
		}
		if l >= 0 && r < len(rs) && alnum(l) && alnum(r) {
			return true
		}
		n := k + 1
		for n < len(rs) && !visible(n) {
			n++
		}
		if strings.ContainsRune(refLeadSymbols, rs[k].r) && n < len(rs) && alnum(n) {
			return true
		}
		p := k - 1
		for p >= 0 && !visible(p) {
			p--
		}
		return rs[k].r == '）' && p >= 0 && alnum(p)
	}
	asciiAfter := func(k int) bool {
		switch rs[k].class {
		case ncFullAlnum:
			return true
		case ncFullSymbol:
			return symbolFolds(k)
		}
		return rs[k].r < utf8.RuneSelf
	}
	var b strings.Builder
	for k, x := range rs {
		switch x.class {
		case ncRemove:
			continue
		case ncJoiner:
			l := k - 1
			for l >= 0 && !visible(l) {
				l--
			}
			r := k + 1
			for r < len(rs) && !visible(r) {
				r++
			}
			if l >= 0 && r < len(rs) && asciiAfter(l) && asciiAfter(r) {
				continue
			}
		case ncFullAlnum:
			b.WriteByte(byte(x.r - fullWidthOffset))
			starts, ends = append(starts, x.pos), append(ends, x.pos+x.size)
			continue
		case ncFullSymbol:
			if symbolFolds(k) {
				b.WriteByte(byte(x.r - fullWidthOffset))
				starts, ends = append(starts, x.pos), append(ends, x.pos+x.size)
				continue
			}
		}
		b.WriteString(src[x.pos : x.pos+x.size])
		for i := 0; i < x.size; i++ {
			starts, ends = append(starts, x.pos+i), append(ends, x.pos+i+1)
		}
	}
	return b.String(), starts, ends
}

// checkAlignment verifies normalizeText(src) against refNormalize and the
// mapping invariants.
func checkAlignment(t *testing.T, src string, got normalizedText) {
	t.Helper()
	wantText, starts, ends := refNormalize(src)
	if got.text != wantText {
		t.Fatalf("text %+q, reference %+q (src %+q)", got.text, wantText, src)
	}
	if got.src != src {
		t.Fatalf("src not retained")
	}
	if !got.changed {
		if got.text != src {
			t.Fatalf("changed=false but text differs")
		}
		return
	}
	for j := 0; j < len(got.text); j++ {
		s, e := got.srcStart(j), got.srcEnd(j)
		if s != starts[j] || e != ends[j] {
			t.Fatalf("byte %d: source [%d,%d), reference [%d,%d) (src %+q)", j, s, e, starts[j], ends[j], src)
		}
		if s < 0 || s >= e || e > len(src) {
			t.Fatalf("byte %d: bad range [%d,%d)", j, s, e)
		}
		if j > 0 && (s < got.srcEnd(j-1)) {
			t.Fatalf("byte %d: ranges overlap or decrease", j)
		}
	}
	next := 0
	for _, r := range got.runs {
		if r.norm != next || r.n <= 0 || (r.width != 1 && r.width != 3) {
			t.Fatalf("bad run %+v (expected norm=%d)", r, next)
		}
		next += r.n
	}
	if next != len(got.text) {
		t.Fatalf("runs cover %d bytes, text has %d", next, len(got.text))
	}
}

// TestNormalizeText_Differential compares normalizeText with refNormalize on
// random strings, then checks span mappings.
func TestNormalizeText_Differential(t *testing.T) {
	alphabet := []string{
		"a", "Z", "4", "@", ".", " ", "-", "é", "中", "ب", "क्", "👩",
		"\u200B", "\u00AD", "\u2060", "\u2062", "\uFEFF", "\u200C", "\u200D",
		"\uFF14", "\uFF41", "\uFF3A", "\uFF20", "\uFF0E", "\uFF0C", "\uFF5E", "\uFF01",
		"\uFF0B", "\uFF08", "\uFF09", "\uFF0D", "\uFF0F", "\uFF03", "\uFF3F", "\uFF1A",
		"\uFF71", "\u3000", "\x1b", "\xff",
	}
	rng := rand.New(rand.NewSource(20261221))
	for iter := 0; iter < 6000; iter++ {
		var b strings.Builder
		for n := rng.Intn(14); n >= 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		src := b.String()
		got := normalizeText(src)
		checkAlignment(t, src, got)
		checkSpanMapping(t, src, got)
	}
}

// TestPatternText_Cases runs normalizeText, then patternText.
func TestPatternText_Cases(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"no-break spaces", "046\u00A0454\u202F286", "046 454 286"},
		{"before a full-width digit", "1\u00A0\uFF11", "1 1"},
		{"joiners go with the space", "046\u00A0\u200D454\u00A0\u200D286", "046 454 286"},
		{"invisibles on both sides", "1\u200B\u200C\u00A0\u200D2", "1 2"},
		{"after a title", "Dr.\u00A0med. 1\u00A0Mai", "Dr.\u00A0med. 1\u00A0Mai"},
		{"two no-break spaces", "1\u00A0\u00A02", "1\u00A0\u00A02"},
		{"next to a letter", "a\u00A01 1\u00A0b", "a\u00A01 1\u00A0b"},
		{"at the edges", "\u00A01 2\u00A0", "\u00A01 2\u00A0"},
		{"joiner by a kept space", "1\u200D\u00A0x", "1\u200D\u00A0x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			norm := normalizeText(tc.in)
			got := patternText(norm.text)
			if got.text != tc.want {
				t.Fatalf("patternText(%+q) = %+q, want %+q", norm.text, got.text, tc.want)
			}
			checkPatternAlignment(t, norm.text, got)
		})
	}
}

// refPatternText is a rune-by-rune reference for patternText: the text and,
// per output byte, its source range.
func refPatternText(src string) (text string, starts, ends []int) {
	type rn struct {
		r         rune
		pos, size int
	}
	var rs []rn
	for i := 0; i < len(src); {
		r, n := utf8.DecodeRuneInString(src[i:])
		rs = append(rs, rn{r, i, n})
		i += n
	}
	inStretch := func(r rune) bool { return r == 0x00A0 || r == 0x202F || r == 0x200C || r == 0x200D }
	var b strings.Builder
	for k := 0; k < len(rs); {
		if !inStretch(rs[k].r) {
			for j := 0; j < rs[k].size; j++ {
				b.WriteByte(src[rs[k].pos+j])
				starts, ends = append(starts, rs[k].pos+j), append(ends, rs[k].pos+j+1)
			}
			k++
			continue
		}
		end, spaces, at := k, 0, -1
		for end < len(rs) && inStretch(rs[end].r) {
			if rs[end].r == 0x00A0 || rs[end].r == 0x202F {
				spaces++
				at = end
			}
			end++
		}
		digit := func(k int) bool { return k >= 0 && k < len(rs) && rs[k].r >= '0' && rs[k].r <= '9' }
		if spaces == 1 && digit(k-1) && digit(end) {
			b.WriteByte(' ')
			starts, ends = append(starts, rs[at].pos), append(ends, rs[at].pos+rs[at].size)
		} else {
			for j := rs[k].pos; j < rs[end-1].pos+rs[end-1].size; j++ {
				b.WriteByte(src[j])
				starts, ends = append(starts, j), append(ends, j+1)
			}
		}
		k = end
	}
	return b.String(), starts, ends
}

// checkPatternAlignment compares patternText(src) with refPatternText.
func checkPatternAlignment(t *testing.T, src string, got normalizedText) {
	t.Helper()
	wantText, starts, ends := refPatternText(src)
	if got.text != wantText || got.src != src {
		t.Fatalf("text %+q, reference %+q (src %+q)", got.text, wantText, src)
	}
	if !got.changed {
		if got.text != src {
			t.Fatalf("changed=false but text differs")
		}
		return
	}
	for j := 0; j < len(got.text); j++ {
		if s, e := got.srcStart(j), got.srcEnd(j); s != starts[j] || e != ends[j] {
			t.Fatalf("byte %d: source [%d,%d), reference [%d,%d) (src %+q)", j, s, e, starts[j], ends[j], src)
		}
	}
}

func TestPatternText_Differential(t *testing.T) {
	alphabet := []string{"1", "9", "a", " ", "-", "é", "€", "\u3000", "\u00A0", "\u202F", "\u200C", "\u200D", "\xff", "\xe2"}
	rng := rand.New(rand.NewSource(20261228))
	for iter := 0; iter < 6000; iter++ {
		var b strings.Builder
		for n := rng.Intn(14); n >= 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		checkPatternAlignment(t, b.String(), patternText(b.String()))
	}
}

// FuzzNormalizeText runs the same checks on fuzzer input.
func FuzzNormalizeText(f *testing.F) {
	for _, s := range []string{
		"jane\u200B@example.com", "jane\uFF20example.com", "4000\u200D0012\u200D3456",
		"\uFF14\uFF10\uFF10\uFF10", "DE12\u200B3456", "a\u200D\uFF20\u200Bb", "中\u200D\uFF20b",
		"من می\u200Cخواهم", "\xEF\xBC\u200B",
		"Call \uFF0B\uFF14\uFF14 \uFF12\uFF10", "电话\uFF1A\uFF0B\uFF14\uFF14", "Tel. \uFF08\uFF10\uFF13\uFF10\uFF09 \uFF11",
		"\uFF08注\uFF09\uFF11", "a\uFF09\u200D\uFF0C\u200B\uFF0Bb",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		got := normalizeText(src)
		checkAlignment(t, src, got)
		if len(got.text) <= 64 {
			checkSpanMapping(t, src, got)
		}
	})
}

// checkSpanMapping checks toSource on every rune-aligned span.
func checkSpanMapping(t *testing.T, src string, got normalizedText) {
	t.Helper()
	var bounds []int // rune boundaries of the normalized text
	for i := range got.text {
		bounds = append(bounds, i)
	}
	bounds = append(bounds, len(got.text))
	// Source rune boundaries as the decoder sees them: invalid bytes are
	// their own runes, so RuneStart is not enough.
	srcBound := map[int]bool{len(src): true}
	for i := range src {
		srcBound[i] = true
	}
	_, starts, ends := refNormalize(src)
	for a := 0; a < len(bounds); a++ {
		for b := a + 1; b < len(bounds); b++ {
			s, e := bounds[a], bounds[b]
			os, oe, ok := got.toSource(s, e)
			if !ok {
				t.Fatalf("toSource(%d,%d) not ok for %+q", s, e, src)
			}
			// Source UTF-8 boundaries; no widening should be needed.
			if !srcBound[os] || !srcBound[oe] {
				t.Fatalf("toSource(%d,%d) = [%d,%d) not on rune boundaries of %+q", s, e, os, oe, src)
			}
			if !got.changed {
				if os != s || oe != e {
					t.Fatalf("identity toSource(%d,%d) = [%d,%d)", s, e, os, oe)
				}
				continue
			}
			if got.srcStart(s) != os || got.srcEnd(e-1) != oe {
				t.Fatalf("toSource(%d,%d) = [%d,%d), want [%d,%d)", s, e, os, oe, got.srcStart(s), got.srcEnd(e-1))
			}
			// Every source byte in the span produced a byte in [s,e) or was
			// removed.
			for p := os; p < oe; p++ {
				produced := false
				for j := s; j < e; j++ {
					if starts[j] <= p && p < ends[j] {
						produced = true
						break
					}
				}
				if produced {
					continue
				}
				q := p
				for q > 0 && !srcBound[q] {
					q--
				}
				r, _ := utf8.DecodeRuneInString(src[q:])
				if c := classifyNormRune(r); c != ncRemove && c != ncJoiner {
					t.Fatalf("toSource(%d,%d) = [%d,%d) covers visible source byte %d (%+q) of %+q", s, e, os, oe, p, r, src)
				}
			}
		}
	}
}

func TestFindingsToSource(t *testing.T) {
	src := "IBAN: DE12\u200B3456 \uFF0Cx"
	nt := normalizeText(src)
	if nt.text != "IBAN: DE123456 \uFF0Cx" {
		t.Fatalf("setup: %+q", nt.text)
	}
	findings := []RecognizerResult{
		{Start: 6, End: 14, EntityType: "A"},   // DE123456 -> covers the ZWSP
		{Start: 6, End: 99, EntityType: "B"},   // End past text: clamped, kept
		{Start: 5, End: 5, EntityType: "C"},    // empty: dropped
		{Start: -1, End: 3, EntityType: "D"},   // negative: dropped
		{Start: 16, End: 17, EntityType: "E"},  // mid-rune inside the kept "，": widened
		{Start: 99, End: 100, EntityType: "F"}, // past the end: dropped
	}
	got := nt.findingsToSource(findings)
	want := map[string]string{
		"A": "DE12\u200B3456",
		"B": "DE12\u200B3456 \uFF0Cx",
		"E": "\uFF0C",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d findings, want %d: %+v", len(got), len(want), got)
	}
	for _, r := range got {
		if s := src[r.Start:r.End]; s != want[r.EntityType] {
			t.Errorf("%s: %+q, want %+q", r.EntityType, s, want[r.EntityType])
		}
	}
}

func TestFindingsToSource_IdentityIsNoOp(t *testing.T) {
	nt := normalizeText("plain text")
	in := []RecognizerResult{{Start: 0, End: 5}, {Start: 3, End: 99}}
	got := nt.findingsToSource(append([]RecognizerResult(nil), in...))
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("identity normalization changed findings: %+v", got)
	}
}

func TestNormalizeTerms(t *testing.T) {
	plain := []string{"a", "b", "中，测"}
	if got := normalizeTerms(plain); &got[0] != &plain[0] {
		t.Fatalf("unchanged terms should be returned as is")
	}
	in := []string{"keep", "jane\uFF20example\uFF0Ecom", "x\u200By", "\uFF03\uFF11\uFF12", "\uFF01\uFF11\uFF12", "\uFF21\uFF22\uFF0D", "ab\u200D"}
	got := normalizeTerms(in)
	want := []string{
		"keep",
		"jane@example.com",
		"xy",
		"#12",             // a lead symbol before a digit folds on its own too
		"\uFF0112", "!12", // leading non-lead symbol: kept alone, folded between letters in text
		"AB\uFF0D", "AB-", // trailing symbol: kept alone, folded between letters in text
		"ab\u200D", "ab", // trailing joiner: kept alone, removed before ASCII
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+q\nwant %+q", got, want)
	}
	if in[1] != "jane\uFF20example\uFF0Ecom" {
		t.Fatalf("input slice modified")
	}
	if normalizeTerms(nil) != nil {
		t.Fatalf("nil in, non-nil out")
	}
}

func TestBackfillFindings_Resolved(t *testing.T) {
	src := "Tel 0149 708.165-3352 \u200B und X15\u2062ABC end"
	at := func(sub string) (int, int) {
		i := strings.Index(src, sub)
		if i < 0 {
			t.Fatalf("setup: %q not in src", sub)
		}
		return i, i + len(sub)
	}
	ks, ke := at("0149 708.165")
	k2s, k2e := at("ABC")
	kept := []RecognizerResult{
		{Start: ks, End: ke, EntityType: "ID", Score: 1},
		{Start: k2s, End: k2e, EntityType: "AU_ACN", Score: 1},
	}
	ps, pe := at("708.165-3352")
	is, ie := at("X15\u2062ABC")
	ws, we := at(" \u200B ")
	shadow := []RecognizerResult{
		{Start: ps, End: pe, EntityType: "PHONE_NUMBER", Score: 0.9, RecognizerName: "Phone"},
		{Start: is, End: ie, EntityType: "ID", Score: 0.8, RecognizerName: "Id"},
		{Start: ws, End: we, EntityType: "WS", Score: 0.8}, // whitespace and ZWSP only: not added
		{Start: ks, End: ke, EntityType: "ID", Score: 1},   // fully covered: not added
	}
	got := backfillFindings(src, append([]RecognizerResult(nil), kept...), shadow, true)
	var surf []string
	for _, r := range got {
		surf = append(surf, r.EntityType+":"+src[r.Start:r.End])
	}
	want := []string{"ID:0149 708.165", "PHONE_NUMBER:-3352", "ID:X15\u2062", "AU_ACN:ABC"}
	if !reflect.DeepEqual(surf, want) {
		t.Fatalf("got %+q\nwant %+q", surf, want)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Start < got[i-1].End {
			t.Fatalf("overlap between %+v and %+v", got[i-1], got[i])
		}
	}
	if got[1].Score != 0.9 || got[1].RecognizerName != "Phone" {
		t.Fatalf("piece lost its attribution: %+v", got[1])
	}
}

func TestBackfillFindings_Unresolved(t *testing.T) {
	kept := []RecognizerResult{{Start: 0, End: 4, EntityType: "X", Score: 0.5}}
	shadow := []RecognizerResult{
		{Start: 0, End: 4, EntityType: "X", Score: 0.9}, // same span and type: score raised
		{Start: 2, End: 6, EntityType: "Y", Score: 0.4}, // overlapping: added whole
	}
	got := backfillFindings("abcdefgh", kept, shadow, false)
	want := []RecognizerResult{
		{Start: 0, End: 4, EntityType: "X", Score: 0.9},
		{Start: 2, End: 6, EntityType: "Y", Score: 0.4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCoveredIntervals(t *testing.T) {
	got := coveredIntervals([]RecognizerResult{
		{Start: 5, End: 8}, {Start: 0, End: 2}, {Start: 1, End: 3}, {Start: 3, End: 4}, {Start: 9, End: 9}, {Start: 7, End: 10},
	})
	want := [][2]int{{0, 4}, {5, 10}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// benchText builds about n bytes of EN/DE prose with PII; dirty adds
// invisibles, a ZWJ-joined card and full-width e-mails (the slow path).
func benchText(n int, dirty bool) string {
	clean := "Patient Herr Müller, geboren 14.03.1962, Hauptstr. 8, 10115 Berlin, Tel 030-12345678. " +
		"Please contact jane.roe@example.com about invoice 4711 before Friday; the account is DE12 3456 7898 7654 3210 00. " +
		"中文测试，日本語のテキストも少し。 "
	noisy := "Patient Herr Mül\u00ADler, geboren 14.03.1962, Haupt\u200Bstr. 8, 10115 Berlin, Tel 030\u200B-12345678. " +
		"Please contact jane.roe\uFF20example\uFF0Ecom about invoice \uFF14\uFF17\uFF11\uFF11 before Friday; card 4000\u200D0012\u200D3456\u200D7899. " +
		"中文测试，日本語のテキストも少し。 "
	para := clean
	if dirty {
		para = noisy
	}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(para)
	}
	return b.String()
}

func BenchmarkNormalizeText(b *testing.B) {
	for _, tc := range []struct {
		name  string
		dirty bool
	}{{"clean-100KB", false}, {"dirty-100KB", true}} {
		text := benchText(100<<10, tc.dirty)
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = normalizeText(text)
			}
		})
	}
}

// normFake is a scripted recognizer that records the texts it sees; fn decides
// the outcome per text.
type normFake struct {
	name string
	fn   func(text string) ([]RecognizerResult, error)

	mu    sync.Mutex
	texts []string
}

func (f *normFake) Name() string                 { return f.name }
func (f *normFake) SupportedEntities() []string  { return []string{"X"} }
func (f *normFake) SupportedLanguages() []string { return []string{"*"} }
func (f *normFake) Analyze(_ context.Context, text string, _ []string, _ string) ([]RecognizerResult, error) {
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	return f.fn(text)
}

// findAll returns an X finding for every occurrence of needle in text.
func findAll(name, needle string) func(string) ([]RecognizerResult, error) {
	return func(text string) ([]RecognizerResult, error) {
		var out []RecognizerResult
		for i := 0; ; {
			k := strings.Index(text[i:], needle)
			if k < 0 {
				return out, nil
			}
			out = append(out, RecognizerResult{Start: i + k, End: i + k + len(needle), Score: 1, EntityType: "X", RecognizerName: name})
			i += k + len(needle)
		}
	}
}

func analyzeWith(t *testing.T, text string, cfg AnalysisConfig, recs ...EntityRecognizer) []RecognizerResult {
	t.Helper()
	reg := NewRecognizerRegistry()
	reg.Add(recs...)
	res, err := NewAnalyzerEngine(reg).Analyze(context.Background(), text, cfg)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	return res
}

func surfaces(text string, res []RecognizerResult) []string {
	var out []string
	for _, r := range res {
		out = append(out, text[r.Start:r.End])
	}
	return out
}

func TestEngineNormalization_PassesPerRecognizerKind(t *testing.T) {
	text := "id=AB\u200BCD"
	pat := &normFake{name: "FakePatternRecognizer", fn: findAll("FakePatternRecognizer", "ABCD")}
	ner := &normFake{name: "FakeNERRecognizer", fn: findAll("FakeNERRecognizer", "ABCD")}
	res := analyzeWith(t, text, AnalysisConfig{}, pat, ner)

	if !reflect.DeepEqual(pat.texts, []string{"id=ABCD", text}) {
		t.Errorf("pattern recognizer saw %+q, want normalized then source text", pat.texts)
	}
	if !reflect.DeepEqual(ner.texts, []string{"id=ABCD"}) {
		t.Errorf("model-backed recognizer saw %+q, want the normalized text only", ner.texts)
	}
	for _, s := range surfaces(text, res) {
		if s != "AB\u200BCD" {
			t.Errorf("finding surface %+q, want the full original surface", s)
		}
	}
	if len(res) != 2 {
		t.Errorf("want one finding per recognizer, got %+v", res)
	}
}

// NER reads the text normalizeText gives; only pattern recognizers read a
// no-break space between digits as a space.
func TestEngineNormalization_NERKeepsNoBreakSpaces(t *testing.T) {
	cases := []struct{ name, text, nerText, patText, id string }{
		{"no other change",
			"SIN 046\u00A0454\u00A0286 bei Dr.\u00A0med. Anna",
			"SIN 046\u00A0454\u00A0286 bei Dr.\u00A0med. Anna",
			"SIN 046 454 286 bei Dr.\u00A0med. Anna",
			"046\u00A0454\u00A0286"},
		{"with joiners and a zero-width space",
			"SIN 046\u00A0\u200D454\u00A0286 bei Dr.\u00A0med. Anna\u200B",
			"SIN 046\u00A0\u200D454\u00A0286 bei Dr.\u00A0med. Anna",
			"SIN 046 454 286 bei Dr.\u00A0med. Anna",
			"046\u00A0\u200D454\u00A0286"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pat := &normFake{name: "FakePatternRecognizer", fn: findAll("FakePatternRecognizer", "046 454 286")}
			ner := &normFake{name: "FakeNERRecognizer", fn: findAll("FakeNERRecognizer", "Anna")}
			res := analyzeWith(t, tc.text, AnalysisConfig{}, pat, ner)
			if want := normalizeText(tc.text).text; want != tc.nerText {
				t.Fatalf("normalizeText = %+q, want %+q", want, tc.nerText)
			}
			if !reflect.DeepEqual(ner.texts, []string{tc.nerText}) {
				t.Errorf("model-backed recognizer saw %+q, want %+q", ner.texts, tc.nerText)
			}
			if !reflect.DeepEqual(pat.texts, []string{tc.patText, tc.text}) {
				t.Errorf("pattern recognizer saw %+q, want pattern text then source text", pat.texts)
			}
			if got := surfaces(tc.text, res); !reflect.DeepEqual(got, []string{tc.id, "Anna"}) {
				t.Errorf("findings %+q", got)
			}
		})
	}
}

func TestEngineNormalization_UnchangedTextRunsOnce(t *testing.T) {
	text := "من می\u200Cخواهم ABCD"
	pat := &normFake{name: "FakePatternRecognizer", fn: findAll("FakePatternRecognizer", "ABCD")}
	res := analyzeWith(t, text, AnalysisConfig{}, pat)
	if !reflect.DeepEqual(pat.texts, []string{text}) {
		t.Errorf("recognizer saw %+q, want the original text once", pat.texts)
	}
	if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"ABCD"}) {
		t.Errorf("got %+q", got)
	}
}

func TestEngineNormalization_DisabledRunsOnceOnOriginal(t *testing.T) {
	text := "id=AB\u200BCD"
	pat := &normFake{name: "FakePatternRecognizer", fn: findAll("FakePatternRecognizer", "ABCD")}
	res := analyzeWith(t, text, AnalysisConfig{DisableTextNormalization: true}, pat)
	if !reflect.DeepEqual(pat.texts, []string{text}) || len(res) != 0 {
		t.Errorf("disabled: saw %+q, findings %+v", pat.texts, res)
	}
}

func TestEngineNormalization_SourcePassFailureKeepsNormalizedFindings(t *testing.T) {
	text := "id=AB\u200BCD"
	for name, fail := range map[string]func(){
		"error": nil,
		"panic": func() { panic("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			pat := &normFake{name: "FakePatternRecognizer"}
			pat.fn = func(s string) ([]RecognizerResult, error) {
				if s == text { // the un-normalized pass
					if fail != nil {
						fail()
					}
					return nil, errors.New("source pass failed")
				}
				return findAll(pat.name, "ABCD")(s)
			}
			res := analyzeWith(t, text, AnalysisConfig{}, pat)
			if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"AB\u200BCD"}) {
				t.Errorf("got %+q", got)
			}
		})
	}
}

func TestEngineNormalization_NormalizedPassFailureKeepsSourceFindings(t *testing.T) {
	// An error on the normalized text must not lose the un-normalized "IBAN".
	text := "IBAN\u200BDE12"
	pat := &normFake{name: "FakePatternRecognizer"}
	pat.fn = func(s string) ([]RecognizerResult, error) {
		if s != text {
			return nil, errors.New("normalized pass failed")
		}
		return findAll(pat.name, "IBAN")(s)
	}
	other := &normFake{name: "OtherPatternRecognizer", fn: findAll("OtherPatternRecognizer", "DE12")}
	res := analyzeWith(t, text, AnalysisConfig{RemoveConflicts: true}, pat, other)
	if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"IBAN", "DE12"}) {
		t.Errorf("got %+q", got)
	}
}

func TestEngineNormalization_BadRecognizerOffsets(t *testing.T) {
	// A span ending past the normalized text is clamped, not dropped.
	text := "x \uFF21\u200B\uFF22"
	pat := &normFake{name: "FakePatternRecognizer", fn: func(s string) ([]RecognizerResult, error) {
		if s == text {
			return nil, nil
		}
		return []RecognizerResult{{Start: 2, End: 50, Score: 1, EntityType: "X", RecognizerName: "FakePatternRecognizer"}}, nil
	}}
	res := analyzeWith(t, text, AnalysisConfig{}, pat)
	if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"\uFF21\u200B\uFF22"}) {
		t.Errorf("got %+q", got)
	}
}

// spanFinder reports entity from the first occurrence of from to the end of
// the next occurrence of to, in whatever text it is given.
func spanFinder(name, entity, from, to string, score float64) func(string) ([]RecognizerResult, error) {
	return func(text string) ([]RecognizerResult, error) {
		i := strings.Index(text, from)
		if i < 0 {
			return nil, nil
		}
		j := strings.Index(text[i:], to)
		if j < 0 {
			return nil, nil
		}
		return []RecognizerResult{{Start: i, End: i + j + len(to), Score: score, EntityType: entity, RecognizerName: name}}, nil
	}
}

func TestEngineNormalization_ShadowPassKeepsModelBackedCoverage(t *testing.T) {
	// The pattern matches "Koch" only after normalization and its higher score
	// evicts the name span; the shadow pass must restore "Gabriele".
	text := "Kunde: Gabriele K\u200Boch\nRechnung"
	newRecs := func() []EntityRecognizer {
		return []EntityRecognizer{
			&normFake{name: "FakeNERRecognizer", fn: spanFinder("FakeNERRecognizer", "PERSON", "Gabriele", "och", 0.5)},
			&normFake{name: "FakeProfessionRecognizer", fn: findAll("FakeProfessionRecognizer", "Koch")},
		}
	}
	on := analyzeWith(t, text, AnalysisConfig{RemoveConflicts: true}, newRecs()...)
	off := analyzeWith(t, text, AnalysisConfig{RemoveConflicts: true, DisableTextNormalization: true}, newRecs()...)
	covered := func(res []RecognizerResult, sub string) bool {
		i := strings.Index(text, sub)
		for p := i; p < i+len(sub); p++ {
			hit := false
			for _, r := range res {
				if r.Start <= p && p < r.End {
					hit = true
				}
			}
			if !hit {
				return false
			}
		}
		return true
	}
	if !covered(off, "Gabriele K\u200Boch") {
		t.Fatalf("setup: the run without normalization should cover the name: %+v", off)
	}
	if !covered(on, "Gabriele K\u200Boch") {
		t.Fatalf("normalization left part of the name in the clear: %+q", surfaces(text, on))
	}
	for i := 1; i < len(on); i++ {
		if on[i].Start < on[i-1].End {
			t.Fatalf("result overlaps: %+v", on)
		}
	}
}

func TestEngineNormalization_PanicOnNormalizedTextKeepsSourceFindings(t *testing.T) {
	text := "a\u200Bb SECRET"
	pat := &normFake{name: "FakePatternRecognizer"}
	pat.fn = func(s string) ([]RecognizerResult, error) {
		if s != text {
			panic("normalized pass blew up")
		}
		return findAll(pat.name, "SECRET")(s)
	}
	for _, removeConflicts := range []bool{false, true} {
		res := analyzeWith(t, text, AnalysisConfig{RemoveConflicts: removeConflicts}, pat)
		if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"SECRET"}) {
			t.Errorf("removeConflicts=%v: got %+q", removeConflicts, got)
		}
	}
}

// TestAnalyze_ShadowPassClampsRecognizerSpans: a recognizer span past either
// end of the text must not crash the pass over the un-normalized text.
func TestAnalyze_ShadowPassClampsRecognizerSpans(t *testing.T) {
	text := "a\u200Bb SECRET"
	for _, span := range [][2]int{{5, 500}, {-1, 4}} {
		for _, removeConflicts := range []bool{false, true} {
			reg := NewRecognizerRegistry()
			reg.Add(&stubRecognizer{name: "Stub", entities: []string{"SECRET"}, languages: []string{"en"},
				results: []RecognizerResult{{Start: span[0], End: span[1], EntityType: "SECRET", Score: 0.9}}})
			res, err := NewAnalyzerEngine(reg).Analyze(context.Background(), text,
				AnalysisConfig{Language: "en", RemoveConflicts: removeConflicts})
			if err != nil {
				t.Fatalf("span %v: %v", span, err)
			}
			for _, r := range res {
				if r.Start < 0 || r.End > len(text) || r.Start >= r.End {
					t.Errorf("span %v, RemoveConflicts=%v: invalid result [%d,%d)", span, removeConflicts, r.Start, r.End)
				}
			}
		}
	}
}

// TestAnalyze_ShadowPassKeepsAllowListedNER: an NER finding whose normalized
// text is allowed stays dropped although its raw text holds a zero-width space.
func TestAnalyze_ShadowPassKeepsAllowListedNER(t *testing.T) {
	text := "Gabriele K\u200Boch"
	for _, removeConflicts := range []bool{false, true} {
		reg := NewRecognizerRegistry()
		reg.Add(&stubRecognizer{name: "NERRecognizer", entities: []string{"PERSON"}, languages: []string{"en"},
			results: []RecognizerResult{{Start: 0, End: len("Gabriele Koch"), EntityType: "PERSON", Score: 0.9}}})
		res, err := NewAnalyzerEngine(reg).Analyze(context.Background(), text,
			AnalysisConfig{Language: "en", AllowList: []string{"gabriele koch"}, RemoveConflicts: removeConflicts})
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 0 {
			t.Errorf("RemoveConflicts=%v: allow-listed name reported: %+v", removeConflicts, res)
		}
	}
}
