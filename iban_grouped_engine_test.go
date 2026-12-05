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

func TestIBANSeparatorsAndCase_DefaultEngine(t *testing.T) {
	eng := DefaultAnalyzerEngine()
	for _, iban := range []string{
		"DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000",
		"DE89-3704-0044-0532-0130-00",
		"de89 3704 0044 0532 0130 00",
		"de89370400440532013000",
	} {
		prefix := "Customer Maria Keller (maria.keller@example.org) disputes a €1,240 card payment from 12 March on account "
		text := prefix + iban + ". Outline the next two steps in plain English."
		start, end := len(prefix), len(prefix)+len(iban)
		for _, lang := range []string{"en", "de"} {
			out, err := eng.Analyze(context.Background(), text, analyzer.AnalysisConfig{Language: lang, RemoveConflicts: true})
			if err != nil {
				t.Fatalf("[%s %q] analyze: %v", lang, iban, err)
			}
			var gotIBAN bool
			for _, r := range out {
				if r.End <= start || r.Start >= end {
					continue
				}
				if r.EntityType == "IBAN_CODE" && r.Start == start && r.End == end {
					gotIBAN = true
					continue
				}
				t.Errorf("[%s %q] unexpected %s over %q", lang, iban, r.EntityType, text[r.Start:r.End])
			}
			if !gotIBAN {
				t.Errorf("[%s %q] expected IBAN_CODE over the full IBAN, got %+v", lang, iban, out)
			}
		}
	}
}
