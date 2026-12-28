package analyzer

import "testing"

// Only RemoveConflictsInText trims a leftover piece's edge line break.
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

// The normalization back-fill also leaves an edge line break in the text.
func TestAppendUncovered_LeftoverWithoutEdgeLineBreak(t *testing.T) {
	src := "node 128.248\n2026-02-23T12:32:55Z"
	nl := len("node 128.248")
	r := RecognizerResult{Start: 5, End: nl + 5, Score: 0.4, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"}
	got := appendUncovered(src, nil, r, [][2]int{{nl + 1, len(src)}})
	if len(got) != 1 || src[got[0].Start:got[0].End] != "128.248" {
		t.Fatalf("got %+v, want one PHONE_NUMBER stretch \"128.248\"", got)
	}
}
