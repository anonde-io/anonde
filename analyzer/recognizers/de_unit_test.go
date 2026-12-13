package recognizers

import (
	"context"
	"reflect"
	"testing"
)

func TestDEUnitRecognizer(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"unit label", "Einheit: 7 01. OG LINKS", []string{"7", "01. OG LINKS"}},
		{"unit read by OCR with a zero", "Einheit: 7 01.0G LINKS", []string{"7", "01.0G LINKS"}},
		{"flat abbreviation", "Musterweg 3, Whg. 12a", []string{"12a"}},
		{"flat number", "Wohnung Nr. 4, 2. Etage", []string{"4", "2. Etage"}},
		{"floor and side", "im 3. Stock rechts", []string{"3. Stock rechts"}},
		{"floor without a side", "Praxis im 1. OG.", []string{"1. OG"}},
		{"units of a drug", "Insulin 12 Einheiten s.c.", nil},
		{"unit without a number", "eine Einheit aus Pflege und Arzt", nil},
		{"unit of alcohol", "ab 3 Einheiten/Tag (1 Einheit: 8–10 g Alkohol)", nil},
		{"floor of a home", "in einem Altbau, 4. Etage, gewohnt", []string{"4. Etage"}},
		{"date is not a floor", "am 01.02.2027 fällig", nil},
	}
	r := NewDEUnitRecognizer()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := r.Analyze(context.Background(), tc.text, nil, "de")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, x := range res {
				got = append(got, tc.text[x.Start:x.End])
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
