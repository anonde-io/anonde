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
	intlaTestRun(t, rec, []intlaTestCase{
		{"separated, no context (context-free surface)", "Kund " + sep + " betalade", sep},
		{"plus separator (100+)", "född " + d[:6] + "+" + d[6:], d[:6] + "+" + d[6:]},
		{"twelve digits separated", "Patient 19" + sep, "19" + sep},
		{"bare ten digits with keyword", "personnummer " + d, d},
		{"bare twelve digits with keyword", "Personnummer: 19" + d, "19" + d},
		{"inflected keyword", "personnumret " + d, d},
		{"samordningsnummer", "samordningsnummer " + coord[:6] + "-" + coord[6:], coord[:6] + "-" + coord[6:]},
		{"Feb 29 in a leap year", "pnr " + leap, leap},
		{"Feb 29 in a non-leap year", "pnr " + noLeap, ""},
		{"month 13", "personnummer " + badMonth, ""},
		{"bad check digit", "Kund " + intlaTestBump(sep), ""},
		{"gated: bare ten digits, no keyword", "Ring " + d, ""},
		{"gated: Swedish mobile written bare", "Ring 0701234567", ""},
		{"PNR in capitals is a booking number", "PNR " + d, ""},
		{"inside a longer number", "Kund 1" + sep, ""},
		{"behind a dialling prefix it is a phone number", "personnummer +46 " + sep, ""},
		{"inside a URL query", "personnummer https://kund.example.se/p?pnr=" + d + "&x=1", ""},
		{"date-time", "2024-05-01 12:00", ""},
		{"phone with extension", "Tel 08-123 456 78", ""},
		{"IBAN", "SE45 5000 0000 0583 9825 7466", ""},
	})
	if got := intlaTestScore(t, rec, "Kund "+sep); got != 0.6 {
		t.Errorf("context-free score %v, want 0.6", got)
	}
	if got := intlaTestScore(t, rec, "personnummer "+sep); got != 0.9 {
		t.Errorf("score with keyword %v, want 0.9", got)
	}
}
