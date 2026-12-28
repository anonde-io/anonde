package recognizers

import (
	"strings"
	"testing"
)

func TestEntityRequested(t *testing.T) {
	for _, tc := range []struct {
		entities []string
		want     bool
	}{
		{nil, true},
		{[]string{"URL", "UK_PASSPORT"}, true},
		{[]string{"url", "uk_passport"}, true},
		{[]string{"UK_PASSPORT"}, false},
	} {
		if got := entityRequested(tc.entities, "URL"); got != tc.want {
			t.Errorf("entityRequested(%v, URL) = %v, want %v", tc.entities, got, tc.want)
		}
	}
}

// TestLinkSpans_Contains: one URL or e-mail address must cover the whole span.
func TestLinkSpans_Contains(t *testing.T) {
	cases := []struct {
		name, text, sub string
		want            bool
	}{
		{"URL path", "see https://example.org/kunden/Q482073154 now", "Q482073154", true},
		{"www", "see www.example.com/a/019174008", "019174008", true},
		{"e-mail local part", "mail Q482073154@example.de", "Q482073154", true},
		{"IDN e-mail", "mail Q482073154@müller.de", "Q482073154", true},
		{"URL with an e-mail", "https://x.example/?to=a@b.de&id=Q482073154", "Q482073154", true},
		{"no link", "ref 2024/123456789", "123456789", false},
		{"after a URL", "https://example.com/u/1 2024/123456789", "123456789", false},
		{"across two links", "https://a.example/x mail@b.example", "x mail", false},
	}
	for _, tc := range cases {
		s := strings.Index(tc.text, tc.sub)
		l := &linkSpans{text: tc.text}
		if got := l.contains(s, s+len(tc.sub)); got != tc.want {
			t.Errorf("%s: contains(%q) = %v, want %v", tc.name, tc.sub, got, tc.want)
		}
	}
}
