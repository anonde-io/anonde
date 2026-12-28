package recognizers_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// Overlap tests through the default patterns-only engine (threshold 0.3,
// conflicts removed): which finding survives where a German ID recognizer and
// an existing one fire on the same characters. Reruns prove the outcome does not
// depend on scheduling. All identifiers are synthetic.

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

// TestDEIDs_EngineKeepsEnclosingFindings pins leak safety: where an ID span
// sits inside or across a wider finding, every listed surface must stay fully
// covered by the engine's findings.
func TestDEIDs_EngineKeepsEnclosingFindings(t *testing.T) {
	e := anonde.DefaultAnalyzerEngine()
	cases := []struct {
		name, lang, text string
		covered          []string
	}{
		{"kvnr in a URL query", "de", "Profil: https://kasse.example.de/u/erika.mustermann?kvnr=Q482073154&geb=12081964",
			[]string{"https://kasse.example.de/u/erika.mustermann?kvnr=Q482073154&geb=12081964"}},
		{"vat in a URL query", "en", "See https://shop.example.com/orders?vat=DE271839468&customer=jane.doe",
			[]string{"https://shop.example.com/orders?vat=DE271839468&customer=jane.doe"}},
		{"rvnr in a URL query", "de", "Link https://example.de/svnr?nr=65170892W538&name=Erika",
			[]string{"https://example.de/svnr?nr=65170892W538&name=Erika"}},
		{"id card in a URL fragment", "de", "Ausweis-Scan: https://cdn.example.de/scan#CF7GH3K2M0",
			[]string{"https://cdn.example.de/scan#CF7GH3K2M0"}},
		{"plates after names", "de", "Kfz-Liste:\nErika Mustermann B-XY 98E\nJonas Weber M-AB 1234",
			[]string{"Erika Mustermann", "B-XY 98E", "Jonas Weber", "M-AB 1234"}},
		{"plate after a holder", "de", "Parkausweis: Kennzeichen K-AB 123, Halter Jonas Weber K-AB 124",
			[]string{"K-AB 123", "Jonas Weber", "K-AB 124"}},
		{"plate after a first name", "de", "Kennzeichen von Erika M-AB 1234",
			[]string{"Erika", "M-AB 1234"}},
		{"plate after a closed-class word", "de", "Das Kennzeichen B-XY 98E wurde notiert.", []string{"B-XY 98E"}},
		{"plate after a possessive", "de", "Ihr Fahrzeug B-XY 98E", []string{"B-XY 98E"}},
		{"plate after a name in English", "en", "License plate of driver Erika Mustermann B-XY 98E", []string{"B-XY 98E"}},
		{"plate after a name in French", "fr", "Plaque Kfz: Erika Mustermann B-XY 98E", []string{"B-XY 98E"}},
		{"LANR after a parenthesised label", "de", "Lebenslange Arztnummer (LANR) 381624401", []string{"381624401"}},
		{"BSNR after a parenthesised label", "de", "Betriebsstättennummer (BSNR) 721234567", []string{"721234567"}},
		{"LANR after a parenthesised name", "de", "LANR (Dr. Weber) 381624401", []string{"381624401"}},
		{"slash tax number after a parenthesised office", "de", "Steuernummer (FA München) 93/815/42177", []string{"93/815/42177"}},
		{"spaced tax number after a parenthesised city", "de", "Steuernummer (Bremen) 97 123 01233", []string{"97 123 01233"}},
		{"LANR after a row counter", "de", "Nr. LANR Name\n1 381624401 Dr. Weber", []string{"381624401"}},
		{"LANR and BSNR joined by a slash", "de", "LANR/BSNR: 381624401/721234567", []string{"381624401", "721234567"}},
		{"RVNR with non-breaking spaces", "de", "Rentenversicherungsnummer 65\u00a0170892\u00a0W\u00a0538", []string{"65\u00a0170892\u00a0W\u00a0538"}},
		{"plate with non-breaking spaces", "de", "Kennzeichen: M\u00a0AB\u00a01234", []string{"M\u00a0AB\u00a01234"}},
		{"VAT ID with narrow non-breaking spaces", "de", "USt-IdNr. DE\u202f271\u202f839\u202f468", []string{"DE\u202f271\u202f839\u202f468"}},
		{"spaced tax number with non-breaking spaces", "de", "Steuernummer 97\u00a0123\u00a001233", []string{"97\u00a0123\u00a001233"}},
		{"phone with a non-breaking space near a LANR label", "de", "LANR siehe unten. Tel. 030\u00a0381624401", []string{"381624401"}},
		{"spaced phone near a tax-number label", "de", "Steuernummer: siehe Bescheid. Tel. +49 53 815 08158",
			[]string{"+49 53 815 08158"}},
		{"phone with parenthesised area code near a BSNR label", "de", "Praxis Dr. Weber, BSNR 721234567, (040) 381234567",
			[]string{"721234567", "(040) 381234"}},
		{"phone with country code near a BSNR label", "de", "Praxis Dr. Weber, BSNR 721234567, +49 (40) 381234567",
			[]string{"721234567", "+49 (40) 38123456"}},
		{"phone near a LANR label", "de", "LANR 381624401 oder (030) 381624401",
			[]string{"381624401", "(030) "}},
		{"slash phone near a tax office", "de", "Finanzamt München +49 089/123/45678",
			[]string{"+49 089"}},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			res := deIDsEngineRun(t, e, c.lang, c.text)
			cov := make([]bool, len(c.text))
			for _, r := range res {
				for i := r.Start; i < r.End; i++ {
					cov[i] = true
				}
			}
			for _, sfc := range c.covered {
				i := strings.Index(c.text, sfc)
				if i < 0 {
					t.Fatalf("surface %q not in text", sfc)
				}
				for j := i; j < i+len(sfc); j++ {
					if !cov[j] {
						t.Errorf("%q: byte %d (%q) not covered; findings: %s", sfc, j, c.text[j:j+1], deIDsEngineKey(c.text, res))
						break
					}
				}
			}
		})
	}
}

// TestDEIDs_PassportCuesInOtherSenses: "Mrz" (März), the verb "Pass" and
// "boarding pass" are no passport cues.
func TestDEIDs_PassportCuesInOtherSenses(t *testing.T) {
	e := anonde.DefaultAnalyzerEngine()
	for _, c := range []struct{ lang, text string }{
		{"de", "Lieferung vom 15. Mrz: Artikel F1234567"},
		{"de", "Gültig bis 15. Mrz. 2025, Seriennummer K3L4M5N6P"},
		{"en", "Pass this coupon code CFG2H5J8K to the cashier."},
		{"en", "Boarding pass: CFG2H5J8K"},
		{"de", "Pass auf! Code CF7GH3K2M bitte eingeben."},
	} {
		for _, r := range deIDsEngineRun(t, e, c.lang, c.text) {
			if r.EntityType == "DE_PASSPORT" || r.EntityType == "DE_ID_CARD" {
				t.Errorf("%s %q: %s", c.lang, c.text, deIDsEngineKey(c.text, []analyzer.RecognizerResult{r}))
			}
		}
	}
	for _, text := range []string{"Pass: CF7GH3K2M", "Sein Pass CF7GH3K2M ist abgelaufen."} {
		found := false
		for _, r := range deIDsEngineRun(t, e, "de", text) {
			found = found || r.EntityType == "DE_PASSPORT"
		}
		if !found {
			t.Errorf("%q: no DE_PASSPORT", text)
		}
	}
}
