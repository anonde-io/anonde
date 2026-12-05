package anonde

import (
	"context"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// The IBAN must win over the CREDIT_CARD / PHONE_NUMBER that used to claim
// its middle digits.
func TestIBANGroupedBeatsCreditCard_DefaultEngine(t *testing.T) {
	eng := DefaultAnalyzerEngine()
	text := "Customer Maria Keller (maria.keller@example.org) disputes a €1,240 card payment from 12 March on account DE89 3704 0044 0532 0130 00. Outline the next two steps in plain English."
	for _, lang := range []string{"en", "de"} {
		out, err := eng.Analyze(context.Background(), text, analyzer.AnalysisConfig{Language: lang, RemoveConflicts: true})
		if err != nil {
			t.Fatalf("[%s] analyze: %v", lang, err)
		}
		var gotIBAN bool
		for _, r := range out {
			span := text[r.Start:r.End]
			if r.EntityType == "CREDIT_CARD" {
				t.Errorf("[%s] unexpected CREDIT_CARD %q", lang, span)
			}
			if r.EntityType == "IBAN_CODE" && span == "DE89 3704 0044 0532 0130 00" {
				gotIBAN = true
			}
		}
		if !gotIBAN {
			t.Errorf("[%s] expected IBAN_CODE over the full grouped IBAN, got %+v", lang, out)
		}
	}
}
