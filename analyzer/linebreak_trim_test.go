package analyzer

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
		s, e := trimLineBreakEdges(text, 1, len(text)-1)
		if got := text[s:e]; got != c.want {
			t.Errorf("trimLineBreakEdges(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// A span outside the text is returned unchanged.
	if s, e := trimLineBreakEdges("ab", 1, 5); s != 1 || e != 5 {
		t.Errorf("out-of-range span changed to [%d,%d)", s, e)
	}
}

// RemoveConflictsInText trims a leftover piece's edge line break; the
// text-less RemoveConflicts cannot and keeps it.
func TestRemoveConflictsInText_LeftoverWithoutEdgeLineBreak(t *testing.T) {
	text := "node 128.248\n2026-02-23T12:32:55Z WARN"
	nl := len("node 128.248")
	in := []RecognizerResult{
		{Start: 5, End: nl + 5, Score: 0.4, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"},
		{Start: nl + 1, End: nl + 21, Score: 0.85, EntityType: "DATE_TIME", RecognizerName: "DateTimeRecognizer"},
	}
	got := RemoveConflictsInText(text, append([]RecognizerResult(nil), in...))
	if len(got) != 2 || text[got[0].Start:got[0].End] != "128.248" || got[1] != in[1] {
		t.Fatalf("got %+v, want PHONE_NUMBER \"128.248\" and the DATE_TIME", got)
	}
	got = RemoveConflicts(append([]RecognizerResult(nil), in...))
	if len(got) != 2 || text[got[0].Start:got[0].End] != "128.248\n" {
		t.Fatalf("text-less: got %+v, want PHONE_NUMBER \"128.248\\n\"", got)
	}
}

// The normalization back-fill leaves a line break at the edge of an
// uncovered stretch in the text, as the resolver does for leftover pieces.
func TestAppendUncovered_LeftoverWithoutEdgeLineBreak(t *testing.T) {
	src := "node 128.248\n2026-02-23T12:32:55Z"
	nl := len("node 128.248")
	r := RecognizerResult{Start: 5, End: nl + 5, Score: 0.4, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"}
	got := appendUncovered(src, nil, r, [][2]int{{nl + 1, len(src)}})
	if len(got) != 1 || src[got[0].Start:got[0].End] != "128.248" {
		t.Fatalf("got %+v, want one PHONE_NUMBER stretch \"128.248\"", got)
	}
}
