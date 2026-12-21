package recognizers_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// Lane L5 overlap tests through the default engine (patterns only), with the
// server's defaults: score threshold 0.3, conflicts removed. Each case pins
// which finding survives where an L5 recognizer and an existing one fire on
// the same characters, and reruns the engine to prove the outcome does not
// depend on recognizer scheduling (SortResults is unstable, so an exact tie
// of span, score and length would flip between runs). All identifiers are
// synthetic.

type deIDsEngineCase struct {
	name     string
	lang     string
	text     string
	surface  string // the characters in question
	want     string // entity type that must cover surface after conflicts
	notTypes []string
}

func deIDsEngineRun(t *testing.T, e *analyzer.AnalyzerEngine, lang, text string) []analyzer.RecognizerResult {
	t.Helper()
	res, err := e.Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language:        lang,
		ScoreThreshold:  0.3,
		RemoveConflicts: true,
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	return res
}

func deIDsEngineKey(text string, res []analyzer.RecognizerResult) string {
	s := ""
	for _, r := range res {
		s += fmt.Sprintf("%d:%d:%s:%s:%.3f|", r.Start, r.End, r.EntityType, text[r.Start:r.End], r.Score)
	}
	return s
}

func TestDEIDs_EngineOverlaps(t *testing.T) {
	e := anonde.DefaultAnalyzerEngine()
	cases := []deIDsEngineCase{
		{"kvnr beats generic ID", "de", "Versichertennummer: Q482073154", "Q482073154", "DE_HEALTH_INSURANCE", nil},
		{"rvnr beats generic ID on SV-Nr.", "de", "SV-Nr.: 65170892W538", "65170892W538", "DE_SOCIAL_SECURITY", nil},
		{"GraSCCo-style SV Nr. stays generic ID", "de", "SV Nr.: 1234509876", "1234509876", "ID", nil},
		{"vat beats compound-label ID", "de", "Umsatzsteuer-Identifikationsnummer: DE271839468", "DE271839468", "DE_VAT_ID", nil},
		{"vat failing check still beats compound-label ID", "de", "Umsatzsteuer-Identifikationsnummer: DE271839469", "DE271839469", "DE_VAT_ID", nil},
		{"id card serial beats compound-label ID", "de", "Personalausweisnummer: CF7GH3K2M", "CF7GH3K2M", "DE_ID_CARD", nil},
		{"passport beats compound-label ID", "de", "Reisepassnummer: LM2X4R7T90", "LM2X4R7T90", "DE_PASSPORT", nil},
		{"fuehrerschein beats compound-label ID", "de", "Führerscheinnummer: Q217TKZ83X1", "Q217TKZ83X1", "DE_FUEHRERSCHEIN", nil},
		{"lanr beats compound-label ID", "de", "Arztnummer: 381624401", "381624401", "DE_LANR", nil},
		{"bsnr", "de", "BSNR: 721234567", "721234567", "DE_BSNR", nil},
		{"tax number covers a phone-shaped prefix", "de", "Tel. 0611 98765, Steuernummer 012/345/67890", "012/345/67890", "DE_TAX_NUMBER", nil},
		{"phone keeps a LANR-valid subscriber number", "de", "LANR siehe unten. Tel. 030 381624401", "030 381624401", "PHONE_NUMBER", []string{"DE_LANR"}},
		{"kfz", "de", "Kennzeichen: M AB 1234", "M AB 1234", "DE_KFZ", nil},
		{"handelsregister", "de", "Amtsgericht München HRB 123456", "HRB 123456", "DE_HANDELSREGISTER", nil},
		{"english passport stays with the US recognizer", "en", "Passport number X12345678", "X12345678", "US_PASSPORT", []string{"DE_PASSPORT", "DE_ID_CARD"}},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			first := deIDsEngineRun(t, e, c.lang, c.text)
			key := deIDsEngineKey(c.text, first)
			for i := 0; i < 30; i++ {
				if k := deIDsEngineKey(c.text, deIDsEngineRun(t, e, c.lang, c.text)); k != key {
					t.Fatalf("run %d differs:\n first %s\n now   %s", i, key, k)
				}
			}
			s := -1
			for i := 0; i+len(c.surface) <= len(c.text); i++ {
				if c.text[i:i+len(c.surface)] == c.surface {
					s = i
					break
				}
			}
			if s < 0 {
				t.Fatalf("surface %q not in text", c.surface)
			}
			end := s + len(c.surface)
			covered := false
			for _, r := range first {
				if r.Start < end && r.End > s {
					for _, bad := range c.notTypes {
						if r.EntityType == bad {
							t.Errorf("unexpected %s on %q", bad, c.text[r.Start:r.End])
						}
					}
					if r.EntityType == c.want && r.Start <= s && r.End >= end {
						covered = true
					} else if r.EntityType != c.want {
						t.Errorf("other finding %s %q overlaps %q (all: %s)", r.EntityType, c.text[r.Start:r.End], c.surface, key)
					}
				}
			}
			if !covered {
				t.Errorf("%q not covered by %s; findings: %s", c.surface, c.want, key)
			}
		})
	}
}
