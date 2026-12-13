package recognizers

import (
	"context"
	"slices"
	"testing"
)

func TestDEPhoneRecognizer(t *testing.T) {
	r := NewDEPhoneRecognizer()

	cases := []struct {
		name      string
		text      string
		wantMatch string // exact substring, "" = no match
	}{
		// GraSCCo-observed positives.
		{"slash separator", "Tel.: 08991/23354", "08991/23354"},
		{"area-hyphen-local", "Mobil: 0699-15099887", "0699-15099887"},
		{"parenthesized area", "Tel. (0461) 708 - 223 erreichbar", "(0461) 708 - 223"},
		{"area-space-local-hyphen-ext", "Fax 0261 210-39989", "0261 210-39989"},
		{"intl AT parens trunk-zero", "Telefon +43(0)333 775-8422334", "+43(0)333 775-8422334"},
		{"intl AT parens area", "Direkt +43 (453) 14", "+43 (453) 14"},

		// Negative cases.
		{"plain bare number", "Patient 0815 hat...", ""},
		{"date-like", "vom 01.02.2023 bis...", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := r.Analyze(context.Background(), tc.text, nil, "de")
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			if tc.wantMatch == "" {
				if len(res) > 0 {
					t.Fatalf("expected no match, got %d: %+v", len(res), res)
				}
				return
			}
			if len(res) == 0 {
				t.Fatalf("expected match %q, got none", tc.wantMatch)
			}
			got := tc.text[res[0].Start:res[0].End]
			if got != tc.wantMatch {
				t.Fatalf("matched %q, want %q", got, tc.wantMatch)
			}
		})
	}
}

// A phone match extends over the groups that end the same number, and no
// further. Each case lists the exact spans expected.
func TestDEPhoneRecognizer_Tail(t *testing.T) {
	r := NewDEPhoneRecognizer()
	cases := []struct {
		name, text string
		want       []string
	}{
		{"fourth group", "Telefon 040 123 456 78", []string{"040 123 456 78"}},
		{"extension", "T 040 123456-12", []string{"040 123456-12"}},
		{"extension with spaces", "Telefon (040) 12 34 56 - 0", []string{"(040) 12 34 56 - 0"}},
		{"two groups after the area", "Fax 0461 708 22 31", []string{"0461 708 22 31"}},

		{"amount after the number", "Tel 040 123456 12,50 EUR", []string{"040 123456"}},
		{"date after the number", "Tel 040 123456 12.05.2026", []string{"040 123456"}},
		{"postal code after the number", "Tel 040 123456 12345 Hamburg", []string{"040 123456"}},
		{"group on the next line", "Tel 040 123456\n-12", []string{"040 123456"}},
		{"no more than 15 digits", "040 1234 5678 9012 3456", []string{"040 1234 5678 9012"}},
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
