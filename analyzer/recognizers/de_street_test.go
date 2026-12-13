package recognizers

import (
	"context"
	"slices"
	"testing"
)

func TestDEStreetRecognizer(t *testing.T) {
	r := NewDEStreetRecognizer()

	cases := []struct {
		name        string
		text        string
		mustContain []string // each substring must appear in at least one matched span; nil = no match expected
	}{
		// Real GraSCCo shapes.
		{"adj + Str. + number", "Anschrift: Friesische Str. 21 a, 24937 Flensburg", []string{"Friesische Str. 21"}},
		{"compound Hauptstr", "wohnhaft Hauptstr. 8", []string{"Hauptstr. 8"}},
		{"compound Florgasse", "Florgasse 2 ist die Adresse", []string{"Florgasse 2"}},
		{"compound Gartenpfad", "Adresse: Gartenpfad 44", []string{"Gartenpfad 44"}},
		{"compound Sauerbruchplatz", "Sauerbruchplatz 8 erreichbar", []string{"Sauerbruchplatz 8"}},
		{"compound straße", "Kantstraße 21", []string{"Kantstraße 21"}},
		// Negative: prep form ("Am Bauch", "Im Bett") deliberately not
		// matched; too ambiguous in clinical text.
		{"prep form should not match", "Schmerzen Am Bauch und Im Bett.", nil},
		// Negative: common clinical compound endings that used to FP.
		{"Vorgang must not match", "Operativer Vorgang abgeschlossen.", nil},
		{"Anstieg must not match", "Anstieg der Leukozyten.", nil},
		{"Ohrring must not match", "Schmuck wie Ohrring entfernt.", nil},
		// -damm, -wall and other endings need a house number.
		{"compound damm", "Musterdamm 15 · 12345 Musterstadt", []string{"Musterdamm 15"}},
		{"compound wall", "Glockenwall 19 - 12345 Musterstadt", []string{"Glockenwall 19"}},
		{"compound ufer", "Am Hafen: Spreeufer 6", []string{"Spreeufer 6"}},
		{"damm without a number", "Hämatom am Damm, Dammriss 2. Grades", nil},
		{"wall with a year", "wie bei Steinwall 2005 beschrieben", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := r.Analyze(context.Background(), tc.text, nil, "de")
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			if tc.mustContain == nil {
				if len(res) > 0 {
					got := make([]string, 0, len(res))
					for _, x := range res {
						got = append(got, tc.text[x.Start:x.End])
					}
					t.Fatalf("expected no match for %q, got %v", tc.text, got)
				}
				return
			}
			if len(res) == 0 {
				t.Fatalf("expected matches, got none for text: %s", tc.text)
			}
			gotJoined := ""
			for _, x := range res {
				gotJoined += "|" + tc.text[x.Start:x.End]
			}
			for _, want := range tc.mustContain {
				found := false
				for _, x := range res {
					if tc.text[x.Start:x.End] == want {
						found = true
						break
					}
				}
				if !found {
					// Try substring containment as a fallback (recognizer may
					// match a longer span that still contains the expected text).
					if !contains(gotJoined, want) {
						t.Errorf("expected match containing %q, got: %s", want, gotJoined)
					}
				}
			}
		})
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// A street match extends over the rest of its house number, and no
// further. Each case lists the exact spans expected.
func TestDEStreetRecognizer_HouseNumberRest(t *testing.T) {
	r := NewDEStreetRecognizer()
	cases := []struct {
		name, text string
		want       []string
	}{
		{"range", "Anschrift: Musterstraße 12-14, 12345 Musterstadt", []string{"Musterstraße 12-14"}},
		{"range with en dash and spaces", "Musterweg 3 – 5 in 12345 Musterstadt", []string{"Musterweg 3 – 5"}},
		{"pair with plus", "Grundstück Musterstraße 21+23", []string{"Musterstraße 21+23"}},
		{"slash with a letter", "Musterallee 5/7a", []string{"Musterallee 5/7a"}},
		{"number split by OCR before a postal code", "Musterstraße 21+2 3, 12345 Musterstadt", []string{"Musterstraße 21+2 3"}},
		{"digits split off before a postal code", "Musterstraße 1 03 12345 Musterstadt", []string{"Musterstraße 1 03"}},

		{"dash before a postal code", "Glockenwall 19 - 12345 Musterstadt", []string{"Glockenwall 19"}},
		{"amount after the number", "Musterstraße 12 -3.729,88", []string{"Musterstraße 12"}},
		{"decimal after the number", "Musterstraße 12 - 3,50 EUR", []string{"Musterstraße 12"}},
		{"postal code right after the number", "Musterstraße 12, 12345 Musterstadt", []string{"Musterstraße 12"}},
		{"year range", "Musterstraße 2021–2024", []string{"Musterstraße 2021"}},
		{"no house number", "in der Musterstraße - 3 Häuser weiter", []string{"Musterstraße"}},
		{"range on the next line", "Musterstraße 12\n-14,00", []string{"Musterstraße 12"}},
	}
	for _, tc := range cases {
		res, err := r.Analyze(context.Background(), tc.text, nil, "de")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range res {
			got = append(got, tc.text[x.Start:x.End])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
