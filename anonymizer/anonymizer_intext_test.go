package anonymizer_test

import (
	"strings"
	"testing"

	"github.com/anonde-io/anonde/anonymizer"
	"github.com/anonde-io/anonde/anonymizer/operators"
)

// TestAnonymize_OverlapLeftoverWithoutLetterIsNotReplaced: a phone finding
// across a line break loses to its neighbours; its "\n" leftover must not be
// replaced.
func TestAnonymize_OverlapLeftoverWithoutLetterIsNotReplaced(t *testing.T) {
	text := "ip=240.252.157.112\n2026-02-23T12:32:55Z WARN"
	ip := strings.Index(text, "240.")
	nl := strings.IndexByte(text, '\n')
	ts := nl + 1
	findings := results(
		r(ip, nl, "IP_ADDRESS", 1.0),
		r(nl-3, ts+4, "PHONE_NUMBER", 0.75),
		r(ts, ts+len("2026-02-23T12:32:55Z"), "DATE_TIME", 0.85),
	)
	out, err := anonymizer.NewAnonymizerEngine().Anonymize(text, findings, anonymizer.Config(anonymizer.OperatorMap{
		"*": &operators.Replace{},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "ip=<IP_ADDRESS>\n<DATE_TIME> WARN"; out.Text != want {
		t.Fatalf("got %q, want %q", out.Text, want)
	}
}
