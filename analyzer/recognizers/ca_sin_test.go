package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestCASINRecognizer(t *testing.T) {
	rec := recognizers.NewCASINRecognizer()
	sin := intlaTestLuhn("71234567") // synthetic, Luhn-valid
	grouped := sin[:3] + " " + sin[3:6] + " " + sin[6:]
	hyphen := sin[:3] + "-" + sin[3:6] + "-" + sin[6:]
	temp := intlaTestLuhn("91234567") // 9 series: temporary residents
	zero := intlaTestLuhn("02468024") // 0 series: CRA-assigned tax numbers
	bn := intlaTestLuhn("81234567")   // 8 series: Business Number, not a person
	intlaTestRun(t, rec, []intlaTestCase{
		{"bare", "SIN: " + sin, sin},
		{"spaced", "Your SIN is " + grouped + ".", grouped},
		{"hyphenated", "NAS : " + hyphen, hyphen},
		{"temporary resident", "SIN " + temp, temp},
		{"0 series", "SIN " + zero, zero},
		{"business number series rejected", "SIN " + bn, ""},
		{"bad check digit", "SIN: " + intlaTestBump(sin), ""},
		{"gated: no keyword", "Reference " + sin, ""},
		{"mixed separators", "SIN " + sin[:3] + " " + sin[3:6] + "-" + sin[6:], ""},
		{"inside a longer number", "SIN 1" + sin, ""},
		{"first group of a longer dashed number", "SIN " + hyphen + "-4", ""},
		{"decimal", "SIN " + sin + ".25", ""},
		{"phone +1 10 digits", "SIN line: +1 416 555 0199", ""},
		{"behind a dialling prefix it is a phone number", "SIN: +1 " + grouped, ""},
		{"first three groups of a longer grouped number", "SIN not given. Tel. 030 " + grouped, ""},
		{"last three groups of a longer grouped number", "SIN not given. Tel. " + grouped + " 678", ""},
		{"inside a URL", "SIN lookup https://hr.example.ca/employees/" + sin + "/profile", "URL https://hr.example.ca/employees/" + sin + "/profile"},
		{"joined to its label by a hyphen", "SIN-" + sin, sin},
		{"snake_case JSON key", `{"social_insurance_number":"` + sin + `"}`, sin},
		{"inside an e-mail domain", "SIN x@" + sin + ".example.ca", ""},
		{"date", "SIN issued 2024-05-01", ""},
		{"IBAN", "SIN DE89 3704 0044 0532 0130 00", ""},
		{"price", "SIN fee 123,456,789.00 CAD", ""},
	})
	if got := intlaTestScore(t, rec, "SIN: "+sin); got != 0.9 {
		t.Errorf("score %v, want 0.9", got)
	}
}
