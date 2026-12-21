package recognizers_test

import (
	"context"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// Lower-casing can change a rune's UTF-8 length: "ẞ" (3 bytes) becomes "ß"
// (2), "İ" (2) becomes "i" (1). A recognizer that lower-cases the whole text
// and slices the copy with offsets from the original reads the wrong
// bytes, and panics once the offsets run past the shorter copy. The engine
// turns the panic into a tolerated error, so the recognizer silently finds
// nothing in any document with such a rune.

func casemapRun(t *testing.T, rec analyzer.EntityRecognizer, text, lang string) (out []analyzer.RecognizerResult) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("%s panicked on %q: %v", rec.Name(), text, p)
		}
	}()
	out, err := rec.Analyze(context.Background(), text, nil, lang)
	if err != nil {
		t.Fatalf("%s: %v", rec.Name(), err)
	}
	return out
}

func casemapSurfaces(text string, rs []analyzer.RecognizerResult, entity string) []string {
	var out []string
	for _, r := range rs {
		if entity == "" || r.EntityType == entity {
			out = append(out, text[r.Start:r.End])
		}
	}
	sort.Strings(out)
	return out
}

func TestCaseMap_RecognizersKeepOriginalOffsets(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		rec  analyzer.EntityRecognizer
		lang string
		text string
		want []string // surfaces, sorted
	}{
		// us_bank.go: the L7 reviewer's repro panicked
		// ("slice bounds out of range [:30] with length 28").
		{"us bank, Turkish label without a keyword", recognizers.NewUSBankRecognizer(), "en",
			"KİMLİK NUMARASI: 12345678950", nil},
		{"us bank, dotted I before, digits at the end", recognizers.NewUSBankRecognizer(), "en",
			"Account at İŞ BANKASI: 12345678", []string{"12345678"}},
		{"us bank, keyword right after the number", recognizers.NewUSBankRecognizer(), "en",
			"İİİİİİ 12345678 account", []string{"12345678"}},
		// de_postal_code.go: a bare PLZ is kept only with an address word in
		// the 60 bytes before it.
		{"de postal code, capital sharp s before a bare PLZ", recognizers.NewDEPostalCodeRecognizer(), "de",
			"WEIẞE STRAẞE, GROẞE STRAẞE, SCHLOẞSTRAẞE, FLIEẞWEG, PLZ 12345", []string{"12345"}},
		{"de postal code, trigger at the window edge", recognizers.NewDEPostalCodeRecognizer(), "de",
			"GROẞE GROẞE GROẞE GROẞE Anschrift: Hausnummer und Etage leider noch ganz unbekannt, 12345", []string{"12345"}},
		// de_date_context.go: a bare year is kept only with a date word in
		// the 40 bytes before it.
		{"de date context, capital sharp s before a bare year", recognizers.NewDEDateContextRecognizer(), "de",
			"GROẞE STRAẞE, WEIẞE STRAẞE, FLIEẞWEG: Behandlung seit 1995", []string{"1995"}},
		{"de date context, trigger at the window edge", recognizers.NewDEDateContextRecognizer(), "de",
			"GROẞE GROẞE GROẞE GROẞE GROẞE GROẞE Aufnahme, danach leider ohne Notiz, 1995 erledigt.", []string{"1995"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := casemapSurfaces(tc.text, casemapRun(t, tc.rec, tc.text, tc.lang), "")
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("%s(%q) = %q, want %q", tc.rec.Name(), tc.text, got, tc.want)
			}
		})
	}
}

// The window-edge cases above put the trigger where the original window
// (60 bytes before a PLZ, 40 before a year) still reaches it but a window
// read from the lower-cased copy, K bytes shorter, does not: W-K < gap <= W.
// Pin that, so the cases keep testing the edge if a window size changes.
func TestCaseMap_WindowEdgeFixtures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text, trigger, value string
		window               int
	}{
		{"GROẞE GROẞE GROẞE GROẞE Anschrift: Hausnummer und Etage leider noch ganz unbekannt, 12345", "Anschrift", "12345", 60},
		{"GROẞE GROẞE GROẞE GROẞE GROẞE GROẞE Aufnahme, danach leider ohne Notiz, 1995 erledigt.", "Aufnahme", "1995", 40},
	} {
		gap := strings.Index(tc.text, tc.value) - strings.Index(tc.text, tc.trigger)
		shift := len(tc.text) - len(strings.ToLower(tc.text))
		if gap+shift <= tc.window || gap > tc.window {
			t.Fatalf("%q: trigger %d bytes before the value, shift %d, window %d: not at the window edge", tc.text, gap, shift, tc.window)
		}
	}
}

// EmailRecognizer: the local part and the domain may hold non-ASCII letters
// (RFC 6531, internationalised e-mail). The span must start at the first
// letter of the local part; it used to start after the last non-ASCII
// letter, so "auré" of "aurélien.rime@…" stayed in clear text.
func TestEmailRecognizer_NonASCIILocalPart(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	cases := []struct {
		text string
		want []string
	}{
		{"Kontakt: aurélien.rime@outlook.com bitte", []string{"aurélien.rime@outlook.com"}},
		{"élodie@exemple.fr", []string{"élodie@exemple.fr"}},
		{"Mail an jürgen.müller@beispiel.de.", []string{"jürgen.müller@beispiel.de"}},
		{"(Ольга.Петрова@example.com)", []string{"Ольга.Петрова@example.com"}},
		{"İSMAİL.YILMAZ@ÖRNEK.COM.TR", []string{"İSMAİL.YILMAZ@ÖRNEK.COM.TR"}},
		{"françois-xavier+news@société.fr", []string{"françois-xavier+news@société.fr"}},
		{"decomposed: aure\u0301lien@example.com", []string{"aure\u0301lien@example.com"}},
		// ASCII input keeps the old spans: punctuation before the first
		// letter or digit of the local part is not part of the address.
		{"contact me at foo@bar.com please", []string{"foo@bar.com"}},
		{"-- jan.doe@example.co.uk --", []string{"jan.doe@example.co.uk"}},
		{"mailto:-.jan@example.com", []string{"jan@example.com"}},
		{"<a.b-c_d%e+f@x-y.example.org>", []string{"a.b-c_d%e+f@x-y.example.org"}},
		{"a@b.c is too short; user@localhost has no TLD", nil},
	}
	for _, tc := range cases {
		got := casemapSurfaces(tc.text, casemapRun(t, rec, tc.text, "en"), "EMAIL_ADDRESS")
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("EmailRecognizer(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// On ASCII text the pattern finds exactly what the old ASCII-only pattern
// found, compared match for match on random strings built from address
// fragments and separators, glued addresses ("a@b.de.c@d.de") and ".."
// runs included.
func TestEmailRecognizer_ASCIIUnchanged(t *testing.T) {
	t.Parallel()
	oldRE := regexp.MustCompile(`(?i)\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`)
	rec := recognizers.NewEmailRecognizer()
	pieces := []string{"a", "Zq", "x9", "0", "_", ".", "-", "+", "%", "@", "@", ".de", ".COM", ".c", " ", ":", "<", ">", "(", "'", "/", "#", "=", "..."}
	rng := rand.New(rand.NewSource(1))
	matches := 0
	for i := 0; i < 300000; i++ {
		var b strings.Builder
		for n := 1 + rng.Intn(16); n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		text := b.String()
		var want [][2]int
		for _, m := range oldRE.FindAllStringIndex(text, -1) {
			want = append(want, [2]int{m[0], m[1]})
		}
		matches += len(want)
		var got [][2]int
		for _, r := range casemapRun(t, rec, text, "en") {
			got = append(got, [2]int{r.Start, r.End})
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%q: got %v, old pattern %v", text, got, want)
		}
	}
	if matches < 1000 {
		t.Fatalf("only %d addresses generated; the comparison proves little", matches)
	}
}

// Around one "@", a match starts no later and ends no earlier than the old
// pattern's: the internationalised alternative only ever adds characters.
// Random strings put ASCII fragments, non-ASCII letters and marks, and ".."
// runs on both sides of one "@". (With several "@" in one run, matches
// cannot overlap, so a domain can take letters the next address would
// start with; the old pattern has the same limit on "a@b.de@c.de", and
// TestEmailRecognizer_ASCIIUnchanged covers several addresses.)
func TestEmailRecognizer_NeverNarrowerThanASCII(t *testing.T) {
	t.Parallel()
	oldRE := regexp.MustCompile(`(?i)\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`)
	rec := recognizers.NewEmailRecognizer()
	pieces := []string{"a", "Zq", "x9", "0", "_", ".", "-", "+", ".de", ".COM", " ", ":", "...", "é", "İ", "ß", "ж", "\u0301", "中", "²"}
	rng := rand.New(rand.NewSource(2))
	side := func() string {
		var b strings.Builder
		for n := rng.Intn(9); n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		return b.String()
	}
	matches := 0
	for i := 0; i < 300000; i++ {
		text := side() + "@" + side()
		res := casemapRun(t, rec, text, "en")
		for _, m := range oldRE.FindAllStringIndex(text, -1) {
			covered := false
			for _, r := range res {
				if r.Start <= m[0] && r.End >= m[1] {
					covered = true
					break
				}
			}
			if !covered {
				t.Fatalf("%q: old match %q [%d:%d] not covered by %v", text, text[m[0]:m[1]], m[0], m[1], res)
			}
			matches++
		}
	}
	if matches < 1000 {
		t.Fatalf("only %d addresses generated; the comparison proves little", matches)
	}
}

// ai4privacy joins tokens with "...". A non-ASCII letter in a local part
// must not let the match run back over the tokens in front: a local part
// has no "..", and running back would overlap the date or phone number
// before it ("…septiembre 1979...Femenino...Profesora...idália57@…").
func TestEmailRecognizer_DotRunsBoundTheLocalPart(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	cases := []struct {
		text string
		want []string
	}{
		{"9º septiembre 1979...Femenino...Profesora...idália57...idália57@outlook.com", []string{"idália57@outlook.com"}},
		{"+99.341.621 2751...131.52.186.136...Idália...Femenino...Prof...1969banonaka...banonaka@tutanota.com",
			[]string{"lia...Femenino...Prof...1969banonaka...banonaka@tutanota.com"}},
		{"1974-10-30T00:00:00...stagoll68...ryaan.berbey...danaï.wolbart63...AS1961@aol.com",
			[]string{"wolbart63...AS1961@aol.com"}},
		{"22toros@aol.com...15...KTM07...KTM07@aol.com", []string{"...15...KTM07...KTM07@aol.com", "22toros@aol.com"}},
	}
	for _, tc := range cases {
		got := casemapSurfaces(tc.text, casemapRun(t, rec, tc.text, "en"), "EMAIL_ADDRESS")
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("EmailRecognizer(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// DEClinicalIDRecognizer: a number after LANR / KVNR / BSNR / RVNR /
// Arztnummer / Betriebsstättennummer is redacted as a generic ID even when
// it fails the checksum of its own recognizer (a typo, a pseudo-number).
// The vectors are L5's synthetic failing vectors; the test first proves the
// L5 recognizer drops each one.
func TestDEClinicalID_NumberLabelAnchors(t *testing.T) {
	t.Parallel()
	id := recognizers.NewDEClinicalIDRecognizer()
	cases := []struct {
		label string
		l5    analyzer.EntityRecognizer
		text  string
		want  string
	}{
		{"LANR", recognizers.NewDELANRRecognizer(), "LANR 381624501", "381624501"},
		{"LANR colon", recognizers.NewDELANRRecognizer(), "Arzt Dr. Weber, LANR: 381624501.", "381624501"},
		{"Arztnummer", recognizers.NewDELANRRecognizer(), "Arztnummer 381624501", "381624501"},
		{"Arzt-Nr.", recognizers.NewDELANRRecognizer(), "Arzt-Nr. 381624501", "381624501"},
		{"KVNR", recognizers.NewDEHealthInsuranceRecognizer(), "KVNR: Q482073155", "Q482073155"},
		{"BSNR", recognizers.NewDEBSNRRecognizer(), "BSNR: 041234567", "041234567"},
		{"Betriebsstättennummer", recognizers.NewDEBSNRRecognizer(), "Betriebsstättennummer 041234567", "041234567"},
		{"BETRIEBSSTÄTTEN-NR", recognizers.NewDEBSNRRecognizer(), "BETRIEBSSTÄTTEN-NR.: 041234567", "041234567"},
		{"RVNR compact", recognizers.NewDESocialSecurityRecognizer(), "RVNR 65170892W539", "65170892W539"},
		{"RVNR grouped", recognizers.NewDESocialSecurityRecognizer(), "RVNR: 65 170892 W 539", "65 170892 W 539"},
	}
	for _, tc := range cases {
		if l5 := casemapRun(t, tc.l5, tc.text, "de"); len(l5) != 0 {
			t.Fatalf("%s: vector %q is valid for %s (%v); the test needs a failing one", tc.label, tc.want, tc.l5.Name(), l5)
		}
		got := casemapSurfaces(tc.text, casemapRun(t, id, tc.text, "de"), "ID")
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: DEClinicalIDRecognizer(%q) = %q, want [%q]", tc.label, tc.text, got, tc.want)
		}
	}

	// The anchors do not take the first group of a longer number (a phone
	// number after the label), nor a word.
	for _, text := range []string{
		"LANR, Tel. 030 381624401",
		"BSNR 030 1234567",
		"KVNR folgt",
	} {
		if got := casemapSurfaces(text, casemapRun(t, id, text, "de"), "ID"); len(got) != 0 {
			t.Errorf("DEClinicalIDRecognizer(%q) = %q, want none", text, got)
		}
	}
}

// Through the default engine: a valid number keeps its own type (the L5
// recognizer outscores the generic ID), and a failing one is still covered.
func TestDEClinicalID_NumberLabelAnchorsInEngine(t *testing.T) {
	t.Parallel()
	e := anonde.DefaultAnalyzerEngine()
	cases := []struct {
		text, surface, want string
	}{
		{"LANR 381624401", "381624401", "DE_LANR"},
		{"LANR 381624501", "381624501", "ID"},
		{"BSNR: 721234567", "721234567", "DE_BSNR"},
		{"BSNR: 041234567", "041234567", "ID"},
		{"RVNR: 65 170892 W 539", "65 170892 W 539", "ID"},
		{"KVNR: Q482073155", "Q482073155", "ID"},
	}
	for _, tc := range cases {
		for run := 0; run < 11; run++ {
			res, err := e.Analyze(context.Background(), tc.text, analyzer.AnalysisConfig{
				Language: "de", ScoreThreshold: 0.3, RemoveConflicts: true,
			})
			if err != nil {
				t.Fatalf("analyze: %v", err)
			}
			s := strings.Index(tc.text, tc.surface)
			var got []string
			for _, r := range res {
				if r.Start <= s && r.End >= s+len(tc.surface) {
					got = append(got, r.EntityType)
				}
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("run %d: %q: %q covered by %q, want [%s]; all %+v", run, tc.text, tc.surface, got, tc.want, res)
			}
		}
	}
}

// The US bank recognizer runs in the engine again on text with "İ": before,
// it panicked there and the engine dropped it.
func TestCaseMap_USBankInEngine(t *testing.T) {
	t.Parallel()
	e := anonde.DefaultAnalyzerEngine()
	text := "Account at İŞ BANKASI: 12345678"
	res, err := e.Analyze(context.Background(), text, analyzer.AnalysisConfig{Language: "en", Entities: []string{"US_BANK_NUMBER"}})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if got := casemapSurfaces(text, res, "US_BANK_NUMBER"); len(got) != 1 || got[0] != "12345678" {
		t.Fatalf("US_BANK_NUMBER on %q = %q, want [12345678]", text, got)
	}
}
