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

// Lower-casing can change a rune's UTF-8 length ("ẞ" -> "ß", "İ" -> "i").
// Slicing a lower-cased copy with original offsets reads the wrong bytes or
// panics, silently disabling the recognizer for that document.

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
		// us_bank.go: slice bounds with a Turkish dotted I.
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

// The window-edge cases above need W-K < gap <= W; pin that so they keep
// testing the edge if a window size changes.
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

// EmailRecognizer: the span starts at the first letter of the local part,
// not after the last non-ASCII letter ("aurélien.rime@…", RFC 6531).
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
		// Punctuation before the first letter or digit is not part of the address.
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

// On ASCII text the recognizer finds exactly what the ASCII-only pattern
// finds, on random address fragments.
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

// Every ASCII-pattern match is covered by one span: the recognizer only adds
// characters ("é@x.com@y.com").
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
		for n := rng.Intn(3); n > 0; n-- {
			text += "@" + side()
		}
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

// A local part has no "..": a non-ASCII letter must not let the match run
// back over "..."-joined tokens ("1979...Femenino...idália57@…").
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

// Two glued addresses: both readings are kept, so nothing the ASCII pattern
// covered is lost.
func TestEmailRecognizer_GluedAddressesKeepTheOldSpans(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	for _, text := range []string{
		"jürgen@müller.de...anna@web.de",
		"jürgen@müller.de@backup.de",
		"é@x.com@y.com",
	} {
		got := casemapSurfaces(text, casemapRun(t, rec, text, "en"), "EMAIL_ADDRESS")
		if len(got) != 1 || got[0] != text {
			t.Errorf("EmailRecognizer(%q) = %q, want the whole text", text, got)
		}
	}
}

// In scripts written without spaces, the local part takes none of the
// letters in front of the address.
func TestEmailRecognizer_NoSpaceScriptsStayOutOfTheLocalPart(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	cases := []struct {
		text, want string
	}{
		{"我的邮箱是abc@qq.com，请联系。", "abc@qq.com"},
		{"请联系张伟zhang.wei@example.com获取报告", "zhang.wei@example.com"},
		{"メールアドレスはtaro.yamada@example.jpです", "taro.yamada@example.jp"},
		{"ติดต่อสมชายที่somchai@example.co.th", "somchai@example.co.th"},
		{"联系人：李雷 léi.li@exemple.fr", "léi.li@exemple.fr"},
		{"サーバーadmin@example.jp", "admin@example.jp"},
		{"ｻｰﾊﾞｰadmin@example.jp", "admin@example.jp"},
	}

	for _, tc := range cases {
		got := casemapSurfaces(tc.text, casemapRun(t, rec, tc.text, "en"), "EMAIL_ADDRESS")
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("EmailRecognizer(%q) = %q, want [%q]", tc.text, got, tc.want)
		}
	}
}

// A local part that ends in a script written without spaces is matched with
// the run in front of "@", so the address is not left in clear.
func TestEmailRecognizer_NoSpaceScriptLocalPart(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	cases := []struct {
		text, want string
	}{
		{"联系人：王伟@example.com 谢谢", "王伟@example.com"},
		{"メール：たなか@example.jp", "たなか@example.jp"},
		{"อีเมล สมชาย@example.co.th", "สมชาย@example.co.th"},
		{"mail wang.王伟@example.com", "wang.王伟@example.com"},
		{"请发给王伟@example.com", "请发给王伟@example.com"},
	}
	for _, tc := range cases {
		got := casemapSurfaces(tc.text, casemapRun(t, rec, tc.text, "en"), "EMAIL_ADDRESS")
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("EmailRecognizer(%q) = %q, want [%q]", tc.text, got, tc.want)
		}
	}
}

// A phone number glued to an e-mail address with a non-ASCII local part stays
// covered.
func TestEmailRE_IntlBKeepsAGluedPhoneNumber(t *testing.T) {
	t.Parallel()
	za := recognizers.NewZAPhoneRecognizer()
	for _, text := range []string{
		"Tel. 030 1234567-anna.müller@praxis.de",
		"Tel. 030 1234567\u0301joerg@praxis.de",
	} {
		s := strings.Index(text, "030")
		covered := false
		for _, r := range casemapRun(t, za, text, "en") {
			if r.Start <= s && r.End >= s+len("030 1234567") {
				covered = true
			}
		}
		if !covered {
			t.Errorf("ZAPhoneRecognizer(%q): %q not covered", text, "030 1234567")
		}
	}
}

// A domain has no empty label: "..." after an internationalised address ends it.
func TestEmailRecognizer_DomainIsADotAtom(t *testing.T) {
	t.Parallel()
	rec := recognizers.NewEmailRecognizer()
	for _, tc := range []struct{ text, want string }{
		{"jürgen@müller.de...Gastón...759...peus", "jürgen@müller.de"},
		{"élodie@exemple.fr..Réné..dupont.org", "élodie@exemple.fr"},
		{"zoë@mail.example.co.uk", "zoë@mail.example.co.uk"},
	} {
		got := casemapSurfaces(tc.text, casemapRun(t, rec, tc.text, "en"), "EMAIL_ADDRESS")
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("EmailRecognizer(%q) = %q, want [%q]", tc.text, got, tc.want)
		}
	}
}

// DEClinicalIDRecognizer: a labelled insurance number is redacted as a generic
// ID even when it fails its own checksum.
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
		// Long form with the acronym in brackets, key=value.
		{"(KVNR):", recognizers.NewDEHealthInsuranceRecognizer(), "Krankenversichertennummer (KVNR): Q482073155", "Q482073155"},
		{"(BSNR):", recognizers.NewDEBSNRRecognizer(), "Betriebsstättennummer (BSNR): 041234567", "041234567"},
		{"(LANR):", recognizers.NewDELANRRecognizer(), "Lebenslange Arztnummer (LANR): 381624501", "381624501"},
		{"bsnr=", recognizers.NewDEBSNRRecognizer(), "bsnr=041234567", "041234567"},
		{"LANR –", recognizers.NewDELANRRecognizer(), "LANR – 381624501", "381624501"},
		// A letter or full-length value is a number on its own.
		{"KVNR then count", recognizers.NewDEHealthInsuranceRecognizer(), "KVNR: Q482073155 2 Kinder", "Q482073155"},
		{"RVNR then count", recognizers.NewDESocialSecurityRecognizer(), "RVNR 65170892W539 12 Beitragsjahre", "65170892W539"},
		{"LANR then count", recognizers.NewDELANRRecognizer(), "LANR 381624501 2 Praxen", "381624501"},
		{"RVNR grouped then count", recognizers.NewDESocialSecurityRecognizer(), "RVNR 65 170892 W 539 12 Jahre", "65 170892 W 539"},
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

	// Several labelled numbers in JSON and key=value text.
	for _, tc := range []struct {
		text string
		want []string
	}{
		{`{"LANR": "381624501", "BSNR": "041234567"}`, []string{"381624501", "041234567"}},
		{"lanr=381624501 bsnr=041234567 kvnr=Q482073155", []string{"381624501", "041234567", "Q482073155"}},
	} {
		got := casemapSurfaces(tc.text, casemapRun(t, id, tc.text, "de"), "ID")
		sort.Strings(got)
		want := append([]string(nil), tc.want...)
		sort.Strings(want)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("DEClinicalIDRecognizer(%q) = %q, want %q", tc.text, got, want)
		}
	}

	// Not the head of a longer number (a phone number), nor a word.
	for _, text := range []string{
		"LANR, Tel. 030 381624401",
		"BSNR 030 1234567",
		"BSNR (030) 1234567",
		"KVNR folgt",
		"Arztnummer (siehe oben) folgt",
		// A description of the number, not the number.
		"LANR (9-stellig)",
		"KVNR (10 Stellen)",
		"KVNR 2024 eingeführt",
		`{"bsnr": 12}`,
		// The head of a longer number.
		"BSNR 030-123 4567",
		"LANR: 030-1234567 89",
		"KVNR Q482073155-030 1234567",
	} {
		if got := casemapSurfaces(text, casemapRun(t, id, text, "de"), "ID"); len(got) != 0 {
			t.Errorf("DEClinicalIDRecognizer(%q) = %q, want none", text, got)
		}
	}

	// Inside a URL: over the URL when URL is requested, else the value alone.
	for _, tc := range []struct{ text, value string }{
		{"https://kasse.example.de/u?kvnr=Q482073155&geb=1", "Q482073155"},
		{"https://praxis.example.de/team#LANR=381624501", "381624501"},
	} {
		for _, entities := range [][]string{nil, {"ID"}} {
			want := tc.text
			if entities != nil {
				want = tc.value
			}
			res, err := id.Analyze(context.Background(), tc.text, entities, "de")
			if err != nil {
				t.Fatal(err)
			}
			if got := casemapSurfaces(tc.text, res, "ID"); len(got) != 1 || got[0] != want {
				t.Errorf("DEClinicalIDRecognizer(%q, %v) = %q, want [%q]", tc.text, entities, got, want)
			}
		}
	}
}

// Through the default engine: a valid number keeps its own type (the German ID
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

// The US bank recognizer must not panic on text with "İ".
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
