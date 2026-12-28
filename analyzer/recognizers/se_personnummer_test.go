package recognizers_test

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestSEPersonnummerRecognizer(t *testing.T) {
	rec := recognizers.NewSEPersonnummerRecognizer()
	d := intlaTestLuhn("811228987")        // 1981-12-28, synthetic
	coord := intlaTestLuhn("850769123")    // samordningsnummer: day 09 + 60
	leap := intlaTestLuhn("000229123")     // Feb 29, year 00
	noLeap := intlaTestLuhn("010229123")   // Feb 29, year 01: not a date
	badMonth := intlaTestLuhn("811328987") // month 13
	sep := d[:6] + "-" + d[6:]
	// Under Swedish the separator-written form needs no keyword.
	intlaTestRunIn(t, rec, "sv", []intlaTestCase{
		{"separated, no keyword", "Kund " + sep + " betalade", sep},
		{"plus separator (100+)", "född " + d[:6] + "+" + d[6:], d[:6] + "+" + d[6:]},
		{"twelve digits separated", "Patient 19" + sep, "19" + sep},
		{"bad check digit", "Kund " + intlaTestBump(sep), ""},
		{"gated: bare ten digits, no keyword", "Ring " + d, ""},
		{"joined to a word by a hyphen", "Faktura INV-" + sep, ""},
	})
	// Outside Swedish every surface needs a keyword.
	intlaTestRunIn(t, rec, "en", []intlaTestCase{
		{"separated, with keyword", "Swedish personal identity number " + sep, sep},
		{"gated: separated, no keyword", "Customer " + sep + " paid", ""},
		{"gated: date-stamped order number", "Order 231205-0004 shipped today", ""},
		{"timestamp in a file name", "personnummer backup-20231205-0830.tar.gz", ""},
	})
	intlaTestRun(t, rec, []intlaTestCase{
		{"bare ten digits with keyword", "personnummer " + d, d},
		{"bare twelve digits with keyword", "Personnummer: 19" + d, "19" + d},
		{"inflected keyword", "personnumret " + d, d},
		{"samordningsnummer", "samordningsnummer " + coord[:6] + "-" + coord[6:], coord[:6] + "-" + coord[6:]},
		{"Feb 29 in a leap year", "pnr " + leap, leap},
		{"Feb 29 in a non-leap year", "pnr " + noLeap, ""},
		{"month 13", "personnummer " + badMonth, ""},
		{"bad check digit", "personnummer " + intlaTestBump(sep), ""},
		{"gated: Swedish mobile written bare", "Ring 0701234567", ""},
		{"PNR in capitals is a booking number", "PNR " + d, ""},
		{"inside a longer number", "personnummer 1" + sep, ""},
		{"inside a www URL after a bracket", "personnummer (www.kund.example.se/p/" + sep + ")", "URL www.kund.example.se/p/" + sep},
		{"inside a URL query", "personnummer https://kund.example.se/p?pnr=" + d + "&x=1", "URL https://kund.example.se/p?pnr=" + d + "&x=1"},
		{"a sole trader's organisation number", "Org.nr " + sep, sep},
		{"date-time", "2024-05-01 12:00", ""},
		{"phone with extension", "Tel 08-123 456 78", ""},
		{"IBAN", "SE45 5000 0000 0583 9825 7466", ""},
	})
	if got := intlaTestScoreIn(t, rec, "sv", "Kund "+sep); got != 0.6 {
		t.Errorf("context-free score %v, want 0.6", got)
	}
	if got := intlaTestScoreIn(t, rec, "sv", "personnummer "+sep); got != 0.9 {
		t.Errorf("sv score with keyword %v, want 0.9", got)
	}
	if got := intlaTestScore(t, rec, "personnummer "+sep); got != 0.9 {
		t.Errorf("en score with keyword %v, want 0.9", got)
	}
	// Behind a dialling prefix the finding covers the prefix and keeps its score.
	for _, text := range []string{"personnummer +46 " + sep, "personnummer 0046 " + sep, "personnummer +46 19" + sep} {
		if got := intlaTestScore(t, rec, text); got != 0.9 {
			t.Errorf("%q: score %v, want 0.9", text, got)
		}
		prefix := text[len("personnummer "):]
		if got := intlaTestSpans(t, rec, text); len(got) != 1 || got[0] != prefix {
			t.Errorf("%q: spans %q, want %q", text, got, prefix)
		}
	}
	if got := intlaTestScore(t, rec, "personnummer ref 00 "+sep); got != 0.9 {
		t.Errorf("a bare 00 token is not a dialling prefix: score %v, want 0.9", got)
	}
}
