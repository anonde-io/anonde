package recognizers

import (
	"strings"
	"testing"
)

func TestUKPostcodeRecognizer(t *testing.T) {
	r := NewUKPostcodeRecognizer()
	ukusRun(t, r, "POSTAL_CODE", []ukusCase{
		{name: "no-break space", text: "Postcode: SW1A\u00a01AA", want: []string{"SW1A\u00a01AA"}},
		{name: "narrow no-break space", text: "Postcode: SW1A\u202f1AA", want: []string{"SW1A\u202f1AA"}},
		{name: "slash list", text: "Postcode: SW1A 1AA/SW1A 2AA", want: []string{"SW1A 1AA", "SW1A 2AA"}},
		// The six UPU/ESFA formats, each next to an address cue.
		{name: "AN NAA", text: "Postcode: M1 1AA", want: []string{"M1 1AA"}, score: 0.4},
		{name: "ANN NAA", text: "Address: M60 1NW", want: []string{"M60 1NW"}},
		{name: "AAN NAA", text: "12 High Road, Croydon CR2 6XH", want: []string{"CR2 6XH"}},
		{name: "AANN NAA", text: "Doncaster DN55 1PT, England", want: []string{"DN55 1PT"}},
		{name: "ANA NAA", text: "delivery to W1P 1HQ please", want: []string{"W1P 1HQ"}},
		{name: "AANA NAA", text: "London EC1A 1BB", want: []string{"EC1A 1BB"}},
		{name: "GIR 0AA", text: "postcode GIR 0AA", want: []string{"GIR 0AA"}},
		{name: "no space", text: "Post code EC1A1BB", want: []string{"EC1A1BB"}},
		{name: "list after one cue", text: "Postcodes: DN55 1PT, DN55 1PU, DN55 1PW", want: []string{"DN55 1PT", "DN55 1PU", "DN55 1PW"}},
		{name: "German cue", text: "Anschrift: 4 Kings Road, Reading RG1 3AR", want: []string{"RG1 3AR"}},
		// A list carries the cue to every item, in both directions.
		{name: "long list", text: "Location: PO8 9HR, PO8 9LG, PO8 9SY, PO8 9SZ, PO8 9TA, PO8 9TB",
			want: []string{"PO8 9HR", "PO8 9LG", "PO8 9SY", "PO8 9SZ", "PO8 9TA", "PO8 9TB"}},
		{name: "list before cue", text: "PO8 9HR; PO8 9LG / PO8 9SY & PO8 9SZ and PO8 9TA or PO8 9TB (postcodes)",
			want: []string{"PO8 9HR", "PO8 9LG", "PO8 9SY", "PO8 9SZ", "PO8 9TA", "PO8 9TB"}},
		{name: "JSON list", text: `"postcode": ["OL12 9DZ", "OL12 9EA"]`, want: []string{"OL12 9DZ", "OL12 9EA"}},
		// Field names and ISO 3166-2:GB region codes.
		{name: "XML key", text: "<PostalCode>ST11 9FJ</PostalCode>", want: []string{"ST11 9FJ"}},
		{name: "snake key", text: `"Postal_Code": "BN8 4SU"`, want: []string{"BN8 4SU"}},
		{name: "region code", text: "Codsall, ENG, WV8 2EL", want: []string{"WV8 2EL"}},
		{name: "French cue", text: "Code postal : SY8 2DD", want: []string{"SY8 2DD"}},
		{name: "Spanish cue", text: "Código Postal: CM9 6QE", want: []string{"CM9 6QE"}},

		// No address cue within the window: format alone is not enough.
		{name: "no cue", text: "Ticket M60 1NW was closed"},
		{name: "cue too far", text: "address" + ukusSpaces(60) + "token M60 1NW"},
		// The list ends at a line break or at anything but a separator.
		// "postcode" is in reach of the first item only.
		{name: "list broken by newline", text: "postcode" + ukusSpaces(40) + "DN55 1PT\nM60 1NW", want: []string{"DN55 1PT"}},
		{name: "list broken by word", text: "postcode" + ukusSpaces(40) + "DN55 1PT see M60 1NW", want: []string{"DN55 1PT"}},
		{name: "list control", text: "postcode" + ukusSpaces(40) + "DN55 1PT, M60 1NW", want: []string{"DN55 1PT", "M60 1NW"}},
		// Inward code never uses C, I, K, M, O or V (ESFA ILR Appendix C).
		{name: "inward C", text: "Postcode: M60 1CW"},
		{name: "inward V", text: "Postcode: M60 1NV"},
		// Second letter of a two-letter area is never I (Home Office BDT).
		{name: "second letter I", text: "Postcode: AI1 1AA"},
		// Upper case only.
		{name: "lower case", text: "postcode: ec1a 1bb"},
		// Not inside a longer token.
		{name: "embedded", text: "address XEC1A 1BBX"},
		// In a URL path, '/' ends a segment: the postcode is reported.
		{name: "in URL", text: "address https://maps.example/EC1A1BB", want: []string{"EC1A1BB"}},
		// Two postcodes in one URL, too far apart to chain.
		{name: "two in one URL", text: "postcode https://maps.example.com/r?a=SW1A1AA&p=" + strings.Repeat("x", 120) + "&b=EC1A1BB", want: []string{"SW1A1AA"}},
		{name: "list in one URL", text: "postcode https://maps.example.com/r?pc=SW1A1AA,EC1A1BB", want: []string{"SW1A1AA", "EC1A1BB"}},
		// Other shapes near address words.
		{name: "US ZIP", text: "Address: 1 Main St, Springfield, IL 62704"},
		{name: "DE PLZ", text: "Anschrift: Hauptstr. 8, 10115 Berlin"},
		{name: "UK VRM", text: "address of keeper of AB51 ABC"},
	})
}

func ukusSpaces(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}
