package recognizers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// TestIDInURL_Engine: an ID that overlaps a URL or e-mail is one finding over
// it, under the ID's type, when the request includes URL (EMAIL_ADDRESS for
// an e-mail); otherwise the ID is reported alone. Every lane follows it.
func TestIDInURL_Engine(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	sin := intlaTestLuhn("71234567")
	cases := []struct {
		name, lang, text, entity, id, link string
	}{
		{"CA SIN in a URL path", "en", "SIN lookup https://hr.example.ca/employees/" + sin + "/profile", "CA_SIN",
			sin, "https://hr.example.ca/employees/" + sin + "/profile"},
		{"ZA ID in a URL query", "en", "ID number https://x.example.com/p?id=8001015009087", "ZA_ID_NUMBER",
			"8001015009087", "https://x.example.com/p?id=8001015009087"},
		{"PH TIN in an e-mail", "en", "TIN 123456789@example.com", "PH_TIN", "123456789", "123456789@example.com"},
		{"DE KVNR in a URL query", "de", "Versichertennummer https://kasse.example.de/u/profil?kvnr=Q482073154&x=1", "DE_HEALTH_INSURANCE",
			"Q482073154", "https://kasse.example.de/u/profil?kvnr=Q482073154&x=1"},
		{"UK passport in a URL", "en", "Passport scan (www.example.com/p?id=123456789)", "UK_PASSPORT",
			"123456789", "www.example.com/p?id=123456789"},
	}
	for _, tc := range cases {
		linkType := "URL"
		if !strings.Contains(tc.link, "/") {
			linkType = "EMAIL_ADDRESS"
		}
		for _, entities := range [][]string{nil, {strings.ToLower(linkType), tc.entity}, {tc.entity}} {
			want := tc.link
			if len(entities) == 1 {
				want = tc.id
			}
			res, err := eng.Analyze(context.Background(), tc.text, analyzer.AnalysisConfig{
				Language: tc.lang, ScoreThreshold: 0.3, RemoveConflicts: true, Entities: entities,
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range res {
				if strings.Contains(tc.link, tc.text[r.Start:r.End]) || strings.Contains(tc.text[r.Start:r.End], tc.id) {
					got = append(got, r.EntityType+" "+tc.text[r.Start:r.End])
				}
			}
			if w := tc.entity + " " + want; len(got) != 1 || got[0] != w {
				t.Errorf("%s, entities %v: got %q, want [%q]", tc.name, entities, got, w)
			}
		}
	}
}
