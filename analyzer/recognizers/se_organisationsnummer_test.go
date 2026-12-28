package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestSEOrganisationsnummerRecognizer(t *testing.T) {
	rec := recognizers.NewSEOrganisationsnummerRecognizer()
	org := intlaTestLuhn("556123456")    // synthetic, third digit 6
	third1 := intlaTestLuhn("551234567") // third digit 1: a personnummer shape
	sep := org[:6] + "-" + org[6:]
	intlaTestRun(t, rec, []intlaTestCase{
		{"separated", "Org.nr " + sep, sep},
		{"bare", "organisationsnummer " + org, org},
		{"English keyword", "Corporate identity number: " + sep, sep},
		{"third digit below 2", "orgnr " + third1, ""},
		{"bad check digit", "orgnr " + intlaTestBump(sep), ""},
		{"gated: no keyword", "Faktura " + sep, ""},
		{"inside a longer number", "orgnr " + sep + "-1", ""},
		{"snake_case JSON key", `{"org_nr":"` + sep + `"}`, sep},
	})
}
