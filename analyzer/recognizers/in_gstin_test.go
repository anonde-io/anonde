package recognizers_test

import (
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestINGSTINRecognizer(t *testing.T) {
	rec := recognizers.NewINGSTINRecognizer()
	g := intlaTestGSTIN("27ABCPK1234F1Z")      // synthetic: state 27, PAN ABCPK1234F
	ladakh := intlaTestGSTIN("38ABCPK1234F1Z") // state 38 (Ladakh)
	state39 := intlaTestGSTIN("39ABCPK1234F1Z")
	entity0 := intlaTestGSTIN("27ABCPK1234F0Z")
	notZ := intlaTestGSTIN("27ABCPK1234F1Y")
	intlaTestRun(t, rec, []intlaTestCase{
		{"labelled", "GSTIN: " + g, g},
		{"lower case", "gstin " + strings.ToLower(g), strings.ToLower(g)},
		{"GST No", "GST No. " + g, g},
		{"state 38", "GSTIN " + ladakh, ladakh},
		{"bad check character", "GSTIN " + intlaTestBump(g), ""},
		{"state 39 does not exist", "GSTIN " + state39, ""},
		{"entity code 0", "GSTIN " + entity0, ""},
		{"fourteenth character not Z", "GSTIN " + notZ, ""},
		{"gated: no keyword", "Ref " + g, ""},
		{"inside a URL", "Verify GSTIN at https://services.example.in/search/" + g + "/status", "URL https://services.example.in/search/" + g + "/status"},
		{"joined to its label by a hyphen", "GSTIN-" + g, g},
		{"PAN alone is not a GSTIN", "GSTIN holder PAN ABCPK1234F", ""},
	})
}
