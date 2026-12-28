package recognizers

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// Shared helpers for the UK and US recognizer tests. Every ID is synthetic: ABA numbers
// come from the checksum, driver numbers from INS57P's layout, postcodes from UPU/ESFA
// format examples.

// ukusCase is one recognizer input; want lists the exact spans reported, in order (empty: none).
type ukusCase struct {
	name  string
	text  string
	want  []string
	score float64 // expected score of every reported span; 0 skips the check
}

func ukusRun(t *testing.T, r analyzer.EntityRecognizer, entity string, cases []ukusCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := r.Analyze(context.Background(), tc.text, nil, "en")
			if err != nil {
				t.Fatalf("analyze: %v", err)
			}
			var got []string
			for _, f := range out {
				if f.EntityType != entity {
					t.Errorf("entity = %q, want %q", f.EntityType, entity)
				}
				if f.RecognizerName != r.Name() {
					t.Errorf("recognizer name = %q, want %q", f.RecognizerName, r.Name())
				}
				if tc.score != 0 && f.Score != tc.score {
					t.Errorf("score for %q = %v, want %v", tc.text[f.Start:f.End], f.Score, tc.score)
				}
				got = append(got, tc.text[f.Start:f.End])
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("spans = %q, want %q (text %q)", got, tc.want, tc.text)
			}
		})
	}
}

func TestParityUKUS_ConstructsAll(t *testing.T) {
	recs := ParityUKUS()
	if len(recs) != 11 {
		t.Fatalf("ParityUKUS() returned %d recognizers, want 11", len(recs))
	}
	seen := map[string]bool{}
	for _, r := range recs {
		if seen[r.Name()] {
			t.Errorf("duplicate Name() %q", r.Name())
		}
		seen[r.Name()] = true
		if strings.HasSuffix(r.Name(), "NERRecognizer") {
			t.Errorf("%s: pattern recognizer must not carry the NER name suffix", r.Name())
		}
		if len(r.SupportedEntities()) != 1 || len(r.SupportedLanguages()) == 0 {
			t.Errorf("%s: entities %v languages %v", r.Name(), r.SupportedEntities(), r.SupportedLanguages())
		}
		// No engine context boost, so scores are fixed.
		if _, ok := r.(analyzer.ContextProvider); ok {
			t.Errorf("%s implements ContextProvider; UK/US scores are meant to be fixed", r.Name())
		}
	}
}

// TestUKUS_ScoresOnGrid guards the bench's silent-fallback canary, which
// treats any score off the 0.05 grid as NER output.
func TestUKUS_ScoresOnGrid(t *testing.T) {
	for _, rec := range ParityUKUS() {
		r := rec.(*ukusRecognizer)
		for i, p := range r.patterns {
			x := p.score * 20
			if d := x - float64(int(x+0.5)); d > 1e-9 || d < -1e-9 {
				t.Errorf("%s pattern %d: score %v is off the 0.05 grid", r.name, i, p.score)
			}
			if p.score < 0.3 || p.score > 1.0 {
				t.Errorf("%s pattern %d: score %v outside [0.3, 1.0] (server threshold is 0.3)", r.name, i, p.score)
			}
		}
	}
}

func TestUKUS_WidenToURLs(t *testing.T) {
	cases := []struct {
		name, text, sub string
		want            string // reported text
	}{
		{"inside https", "see https://bank.example/routing/019174008 now", "019174008", "https://bank.example/routing/019174008"},
		{"inside www", "see www.example.com/a/019174008", "019174008", "www.example.com/a/019174008"},
		{"wrapped www", "Passport scan (www.example.com/p?id=123456789)", "123456789", "www.example.com/p?id=123456789"},
		{"no URL", "routing number 019174008 now", "019174008", "019174008"},
		{"URL after", `{"postcode":"SW1A 1AA","profile":"https://example.com/u/1"}`, "SW1A 1AA", "SW1A 1AA"},
		{"URL after, query", "postcode=SW1A1AA&ref=https://example.com", "SW1A1AA", "SW1A1AA"},
		// urlRE runs across '","' and stops at the first blank of the value.
		{"URL eats head", `{"photo":"https://example.com/p/1","dl":"WALKE 803214 JD 9AB"}`,
			"WALKE 803214 JD 9AB", `https://example.com/p/1","dl":"WALKE 803214 JD 9AB`},
		{"URL eats all", `{"photo":"https://example.com/p/1","postcode":"SW1A1AA"}`, "SW1A1AA",
			`https://example.com/p/1","postcode":"SW1A1AA`},
	}
	for _, tc := range cases {
		s := strings.Index(tc.text, tc.sub)
		urls := urlRE.FindAllStringIndex(tc.text, -1)
		rs, rend := ukusWidenToURLs(urls, s, s+len(tc.sub))
		if got := tc.text[rs:rend]; got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUKUS_URLRequested(t *testing.T) {
	for _, tc := range []struct {
		entities []string
		want     bool
	}{
		{nil, true},
		{[]string{"URL", "UK_PASSPORT"}, true},
		{[]string{"url", "uk_passport"}, true},
		{[]string{"UK_PASSPORT"}, false},
	} {
		if got := ukusURLRequested(tc.entities); got != tc.want {
			t.Errorf("ukusURLRequested(%v) = %v, want %v", tc.entities, got, tc.want)
		}
	}
}

func TestUKUS_CueMatch(t *testing.T) {
	for _, tc := range []struct {
		w, cue string
		want   bool
	}{
		{"the passport number", "passport", true},
		{"passportnumber", "passport", true},
		{"passportno", "passport", true},
		{"driverlicense", "driver license", true},
		{"driverslicense", "drivers license", true},
		{"licenseplate", "license plate", true},
		{"routingnumber", "routing", true},
		{"führerscheinnr.:", "führerschein", true},
		{"regplate", "reg", true},
		// Boundaries still apply.
		{"first", "st", false},
		{"stno1", "st", false},
		{"passports", "passport", false}, // "passports" is its own cue
		{"xdriverlicense", "driver license", false},
		{"driverlicensee", "driver license", false},
		{"passportnumberx", "passport", false},
	} {
		if got := ukusCueMatch(tc.w, tc.cue); got != tc.want {
			t.Errorf("ukusCueMatch(%q, %q) = %v, want %v", tc.w, tc.cue, got, tc.want)
		}
	}
}

func TestUKUS_SplitKeys(t *testing.T) {
	for in, want := range map[string]string{
		"passport_number":  "passport number",
		"passportNumber":   "passport number",
		"PASSPORT_NO":      "passport no",
		"PostalCode":       "postal code",
		"Führerschein-Nr.": "führerschein-nr.",
		"plain words":      "plain words",
	} {
		if got := ukusSplitKeys(in); got != want {
			t.Errorf("ukusSplitKeys(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUKUS_Fragment(t *testing.T) {
	cases := []struct {
		text, sub string
		want      bool
	}{
		// Parts of longer tokens.
		{"Telephone: +999 123456789", "123456789", true},
		{"Telephone: 0099.123456789", "123456789", true},
		{"tel 0099 123456789", "123456789", true},
		{"call (0) 123456789", "123456789", true},
		{"call +123456789", "123456789", true},
		{"ID: XYZ123456789-01", "XYZ123456789", true},
		{"file 123456789.pdf", "123456789", true},
		{"ref 2024/123456789", "123456789", true},
		{"ref XYZ-123456789", "123456789", true},
		// Whole tokens.
		{"Passport: 123456789", "123456789", false},
		{"Passport: 123456789.", "123456789", false},
		{"Passport (123456789)", "123456789", false},
		{"routing 019174008 / 112975502", "112975502", false},
		{"routing 019174008 / 112975502", "019174008", false},
		{"Postcodes: DN55 1PT, DN55 1PU", "DN55 1PU", false},
		{"passport 1234567 123456789", "123456789", false}, // 7-digit group is not a prefix
		{"Nr2 123456789", "123456789", false},
		{"Passport (exp. 2031) 123456789", "123456789", false},
		{"Tel +49 (0) 123456789", "123456789", true},
		{"Passport No.123456789", "123456789", false},
		{"Passport no._123456789", "123456789", false},
		{"Reisepass ausgestellt 2019 673293803", "673293803", false},
		{"Reisepass 2 673293803", "673293803", false},
		{"Reisepass: 673293803.Gültig bis 2031", "673293803", false},
		{"file 123456789.PDF", "123456789", false}, // reported: over-redaction is safe
	}
	for _, tc := range cases {
		s := strings.Index(tc.text, tc.sub)
		if got := ukusFragment(tc.text, s, s+len(tc.sub), false, false); got != tc.want {
			t.Errorf("ukusFragment(%q, %q) = %v, want %v", tc.text, tc.sub, got, tc.want)
		}
	}
}

func TestUKUS_ListGap(t *testing.T) {
	for _, g := range []string{", ", ",", "; ", " / ", " & ", " and ", ", and ", " or ", " und ", " oder ", "\", \"", " "} {
		if !ukusListGap(g) {
			t.Errorf("ukusListGap(%q) = false, want true", g)
		}
	}
	for _, g := range []string{"", "\n", ",\n", " then ", "and", " and", ",and ", " - ", ", see ", "         "} {
		if ukusListGap(g) {
			t.Errorf("ukusListGap(%q) = true, want false", g)
		}
	}
}

// TestUKUS_MultibyteOffsets checks spans land on the right bytes after
// multi-byte runes (German umlauts, CJK) in the cue window and before the span.
func TestUKUS_MultibyteOffsets(t *testing.T) {
	cases := []struct {
		r    analyzer.EntityRecognizer
		text string
		want string
	}{
		{NewUSABARoutingRecognizer(), "Überweisung, Größe egal, Routingnummer 019174008 ✓", "019174008"},
		{NewUKDrivingLicenceRecognizer(), "Führerschein: WALKE803214JD9AB (Fahrerlaubnis)", "WALKE803214JD9AB"},
		{NewUKPostcodeRecognizer(), "Anschrift: 東京 → London EC1A 1BB", "EC1A 1BB"},
		{NewUKPassportRecognizer(), "Reisepass № 673293803", "673293803"},
	}
	for _, tc := range cases {
		out, err := tc.r.Analyze(context.Background(), tc.text, nil, "de")
		if err != nil {
			t.Fatal(err)
		}
		if len(out) != 1 || tc.text[out[0].Start:out[0].End] != tc.want {
			t.Errorf("%s on %q: got %+v, want one span %q", tc.r.Name(), tc.text, out, tc.want)
		}
	}
}
