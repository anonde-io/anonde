package recognizers_test

import (
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestTHTNINRecognizer(t *testing.T) {
	rec := recognizers.NewTHTNINRecognizer()
	id := intlaTestTNIN("310100123456")      // synthetic, province 10
	badProv := intlaTestTNIN("368100123456") // province 68 does not exist
	grouped := id[:1] + " " + id[1:5] + " " + id[5:10] + " " + id[10:12] + " " + id[12:]
	hyphen := strings.ReplaceAll(grouped, " ", "-")
	intlaTestRun(t, rec, []intlaTestCase{
		{"Thai keyword", "เลขประจำตัวประชาชน " + id, id},
		{"Thai keyword glued to the number", "บัตรประชาชน" + id, id},
		{"English keyword", "Thai National ID: " + id, id},
		{"card grouping", "ID card " + grouped, grouped},
		{"card grouping, hyphens", "TNIN " + hyphen, hyphen},
		{"bad check digit", "Thai ID " + intlaTestBump(id), ""},
		{"province that does not exist", "Thai ID " + badProv, ""},
		{"gated: no keyword", "Order " + id, ""},
		// The keyword ends 42 runes (126 bytes) before the number: inside the
		// 64-rune window although it is far outside 64 bytes.
		{"rune window, not bytes", "บัตรประชาชน " + strings.Repeat("ก", 40) + " " + id, id},
		{"keyword beyond the rune window", "บัตรประชาชน " + strings.Repeat("ก", 70) + " " + id, ""},
		{"EAN-13 style barcode without keyword", "EAN " + id, ""},
	})
}
