package analyzer_test

import (
	"context"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// TestEngine_GluedPhoneAndEmailFullyCovered: an e-mail glued to a phone
// number gives overlapping findings; whichever wins, nothing stays in clear
// text.
func TestEngine_GluedPhoneAndEmailFullyCovered(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	cases := []struct{ text, phone, email string }{
		{"Tel. 030 1234567-anna.müller@praxis.de", "030 1234567", "anna.müller@praxis.de"},
		{"+49 170 1234567zoë@web.de", "+49 170 1234567", "zoë@web.de"},
		{"(010) 1234-5678邮箱abc@qq.com", "(010) 1234-5678", "abc@qq.com"},
		// ASCII local part: the e-mail match starts at "1234567".
		{"Tel. 030 1234567-anna.mueller@praxis.de", "030 1234567", "anna.mueller@praxis.de"},
	}
	for _, lang := range []string{"de", "en", "fr", "es", "it"} {
		for _, c := range cases {
			res, err := eng.Analyze(context.Background(), c.text, analyzer.AnalysisConfig{
				Language: lang, ScoreThreshold: 0.3, RemoveConflicts: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			cov := backfillCovered(c.text, res)
			for _, pii := range []string{c.phone, c.email} {
				s := indexOf(t, c.text, pii)
				if leak := backfillLeaks(c.text, s, s+len(pii), cov); leak != "" {
					t.Errorf("%s: %q left in clear text of %q in %q; findings %+v", lang, leak, pii, c.text, res)
				}
			}
		}
	}
}

func indexOf(t *testing.T, text, sub string) int {
	t.Helper()
	for i := 0; i+len(sub) <= len(text); i++ {
		if text[i:i+len(sub)] == sub {
			return i
		}
	}
	t.Fatalf("%q not in %q", sub, text)
	return -1
}
