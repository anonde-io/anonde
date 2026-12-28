package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestTRNationalIDRecognizer(t *testing.T) {
	rec := recognizers.NewTRNationalIDRecognizer()
	id := intlaTestTCKN("234567891") // synthetic
	id2 := intlaTestTCKN("987654321")
	// Only the tenth digit is wrong.
	bad10 := id[:9] + string('0'+(id[9]-'0'+1)%10) + id[10:]
	intlaTestRun(t, rec, []intlaTestCase{
		{"T.C. Kimlik No", "T.C. Kimlik No: " + id, id},
		{"TCKN", "TCKN " + id2, id2},
		{"inflected Turkish keyword", "Kimlik numarası " + id, id},
		{"English keyword", "National ID " + id, id},
		{"bad eleventh digit", "TCKN " + intlaTestBump(id), ""},
		{"bad tenth digit", "TCKN " + bad10, ""},
		{"leading zero", "TCKN 0" + id[1:], ""},
		{"gated: no keyword", "Sipariş " + id, ""},
		{"lower-case tc is not the acronym", "etc " + id, ""},
		{"phone 0 prefix", "TCKN tel 05321234567", ""},
		{"inside a longer number", "TCKN " + id + "9", ""},
		{"all-caps keyword with dotless i", "VATANDAŞLIK NO: " + id, id},
		{"snake_case JSON key", `{"name":"Ali","national_id":"` + id + `"}`, id},
		{"camelCase JSON key", `{"nationalId":"` + id + `"}`, id},
	})
}
