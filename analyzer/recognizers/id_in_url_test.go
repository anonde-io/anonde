package recognizers

import (
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

func TestWidenOver(t *testing.T) {
	cases := []struct {
		name, text, sub string
		want            string // reported text
	}{
		{"inside https", "see https://bank.example/routing/019174008 now", "019174008", "https://bank.example/routing/019174008"},
		{"inside www", "see www.example.com/a/019174008", "019174008", "www.example.com/a/019174008"},
		{"wrapped www", "Passport scan (www.example.com/p?id=123456789)", "123456789", "www.example.com/p?id=123456789"},
		{"no URL", "routing number 019174008 now", "019174008", "019174008"},
		{"URL after", `{"postcode":"SW1A 1AA","profile":"https://example.com/u/1"}`, "SW1A 1AA", "SW1A 1AA"},
		{"URL after, query", "postcode=SW1A1AA&ref=https://example.com", "SW1A1AA", "SW1A1AA"},
		// urlRE runs across '","' and stops at the first blank of the value.
		{"URL eats head", `{"photo":"https://example.com/p/1","dl":"WALKE 803214 JD 9AB"}`,
			"WALKE 803214 JD 9AB", `https://example.com/p/1","dl":"WALKE 803214 JD 9AB`},
		{"URL eats all", `{"photo":"https://example.com/p/1","postcode":"SW1A1AA"}`, "SW1A1AA",
			`https://example.com/p/1","postcode":"SW1A1AA`},
	}
	for _, tc := range cases {
		s := strings.Index(tc.text, tc.sub)
		urls := urlRE.FindAllStringIndex(tc.text, -1)
		rs, rend := widenOver(urls, s, s+len(tc.sub))
		if got := tc.text[rs:rend]; got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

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

// TestWidenFindings: two IDs in one URL give one finding at the higher score;
// a finding outside every URL is kept as it is.
func TestWidenFindings(t *testing.T) {
	text := "see https://x.example/a/111/b/222 and 333"
	at := func(sub string, score float64) analyzer.RecognizerResult {
		i := strings.Index(text, sub)
		return analyzer.RecognizerResult{Start: i, End: i + len(sub), Score: score, EntityType: "ID"}
	}
	urls := urlSpans(text)
	got := widenFindings([]analyzer.RecognizerResult{at("111", 0.5), at("222", 0.7), at("333", 0.4)},
		func(s, e int) (int, int) { return widenOver(urls, s, e) })
	want := []analyzer.RecognizerResult{at("https://x.example/a/111/b/222", 0.7), at("333", 0.4)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
