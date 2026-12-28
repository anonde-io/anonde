package textscan

import "testing"

func TestTrimLineBreakEdges(t *testing.T) {
	cases := []struct{ in, want string }{
		{"128.248\n", "128.248"},
		{"128.248 \r\n", "128.248"},
		{"\n  Schulz", "Schulz"},
		{" Schulz", " Schulz"}, // no line break: the space stays covered
		{"Anna ", "Anna "},     // same at the end
		{"a\nb", "a\nb"},       // an inner line break stays
		{"x\u2028", "x"},       // Unicode line separator
		{"x\u0085", "x"},       // NEL
		{"\t x \t", "\t x \t"}, // tabs and spaces only
		{"ü\n", "ü"},           // multibyte rune before the break
		{"\n", ""},             // all of it
	}
	for _, c := range cases {
		text := "<" + c.in + ">"
		s, e := TrimLineBreakEdges(text, 1, len(text)-1)
		if got := text[s:e]; got != c.want {
			t.Errorf("TrimLineBreakEdges(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// A span outside the text is returned unchanged.
	if s, e := TrimLineBreakEdges("ab", 1, 5); s != 1 || e != 5 {
		t.Errorf("out-of-range span changed to [%d,%d)", s, e)
	}
}
