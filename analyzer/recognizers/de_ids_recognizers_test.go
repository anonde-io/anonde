package recognizers

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// Recognizer-level tests. All identifiers are synthetic (see
// de_ids_checksums_test.go).

// deIDsHit is a finding reduced to what the tests compare.
type deIDsHit struct {
	Entity  string
	Surface string
	Score   float64
}

// deIDsRecognizers returns every German ID recognizer.
func deIDsRecognizers() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		NewDEIDCardRecognizer(),
		NewDEPassportRecognizer(),
		NewDESocialSecurityRecognizer(),
		NewDEHealthInsuranceRecognizer(),
		NewDEVATIDRecognizer(),
		NewDELANRRecognizer(),
		NewDEBSNRRecognizer(),
		NewDETaxNumberRecognizer(),
		NewDEKFZRecognizer(),
		NewDEHandelsregisterRecognizer(),
		NewDEFuehrerscheinRecognizer(),
	}
}

// deIDsAnalyzeAll runs every German ID recognizer over text, sorted by start, then entity.
func deIDsAnalyzeAll(t *testing.T, text string) []deIDsHit {
	t.Helper()
	return deIDsAnalyzeLang(t, text, "de")
}

func deIDsAnalyzeLang(t *testing.T, text, language string) []deIDsHit {
	t.Helper()
	var all []analyzer.RecognizerResult
	for _, r := range deIDsRecognizers() {
		res, err := r.Analyze(context.Background(), text, nil, language)
		if err != nil {
			t.Fatalf("%s: %v", r.Name(), err)
		}
		for _, f := range res {
			if f.RecognizerName != r.Name() {
				t.Fatalf("%s emitted RecognizerName %q", r.Name(), f.RecognizerName)
			}
			if f.Start < 0 || f.End > len(text) || f.Start >= f.End {
				t.Fatalf("%s: bad span %d:%d", r.Name(), f.Start, f.End)
			}
		}
		all = append(all, res...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Start != all[j].Start {
			return all[i].Start < all[j].Start
		}
		return all[i].EntityType < all[j].EntityType
	})
	out := make([]deIDsHit, 0, len(all))
	for _, f := range all {
		out = append(out, deIDsHit{f.EntityType, text[f.Start:f.End], f.Score})
	}
	return out
}

func deIDsExpect(t *testing.T, language, text string, want ...deIDsHit) {
	t.Helper()
	got := deIDsAnalyzeLang(t, text, language)
	if len(want) == 0 {
		want = []deIDsHit{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("text %q\n got  %+v\n want %+v", text, got, want)
	}
}

func TestDEIDs_Recognizers(t *testing.T) {
	t.Parallel()
	const (
		v  = deIDsScoreValidated
		cx = deIDsScoreContext
		so = deIDsScoreSoft
	)
	cases := []struct {
		name string
		text string
		want []deIDsHit
	}{
		// --- Personalausweis / Reisepass ---------------------------------
		{"id card with check digit, no context", "Bitte bringen Sie CF7GH3K2M0 mit.",
			[]deIDsHit{{"DE_ID_CARD", "CF7GH3K2M0", v}}},
		{"id card serial with context", "Personalausweisnummer: CF7GH3K2M",
			[]deIDsHit{{"DE_ID_CARD", "CF7GH3K2M", cx}}},
		{"id card serial without context", "Code CF7GH3K2M bitte eingeben.", nil},
		{"id card failed check digit, context", "Ausweis-Nr. CF7GH3K2M1",
			[]deIDsHit{{"DE_ID_CARD", "CF7GH3K2M1", so}}},
		{"id card failed check digit, no context", "Ticket CF7GH3K2M1 offen.", nil},
		{"passport by context", "Reisepassnummer LM2X4R7T90",
			[]deIDsHit{{"DE_PASSPORT", "LM2X4R7T90", v}}},
		{"passport serial by context", "Passnummer: LM2X4R7T9",
			[]deIDsHit{{"DE_PASSPORT", "LM2X4R7T9", cx}}},
		{"label before value wins", "Ausweisnummer: CF7GH3K2M, Passnummer: LM2X4R7T9",
			[]deIDsHit{{"DE_ID_CARD", "CF7GH3K2M", cx}, {"DE_PASSPORT", "LM2X4R7T9", cx}}},
		{"en: english passport word alone does not gate", "passport number CF7GH3K2M", nil},
		{"english passport word gates in a German request", "Passport: CF7GH3K2M",
			[]deIDsHit{{"DE_PASSPORT", "CF7GH3K2M", cx}}},
		{"en: english passport word types a checked number", "passport number CF7GH3K2M0",
			[]deIDsHit{{"DE_PASSPORT", "CF7GH3K2M0", v}}},
		{"en: english pass word does not gate", "Boarding pass issued. Passport number X12345678", nil},
		{"german short pass label gates", "- Pass: V92K0242F",
			[]deIDsHit{{"DE_PASSPORT", "V92K0242F", cx}}},
		{"german noun Pass gates", "Teilnehmer mit dem Pass M53G5915V und",
			[]deIDsHit{{"DE_PASSPORT", "M53G5915V", cx}}},
		{"german Pass-ID gates", "Mieterin, Pass-ID [L23V9270Z], wohnhaft",
			[]deIDsHit{{"DE_PASSPORT", "L23V9270Z", cx}}},
		{"capital Pass inside a word does not gate", "Passwort FGH123JKL", nil},
		{"en: german passport phrase gates", "German passport no. CF7GH3K2M",
			[]deIDsHit{{"DE_PASSPORT", "CF7GH3K2M", cx}}},
		{"provisional id card", "vorläufiger Personalausweis F1234567",
			[]deIDsHit{{"DE_ID_CARD", "F1234567", cx}}},
		{"provisional shape without context", "Artikel F1234567 lieferbar", nil},
		{"all-digit nine characters are no document", "Ausweisnummer 123456789", nil},
		{"letters outside the ICAO alphabet", "Ausweisnummer AB1234567", nil},
		{"passport MRZ line 2", "P<D<<MUSTER<<ERIKA<<<<<<<<<<\nLM2X4R7T90D<<6408125F2702283<<<<<<<<<<<<<<<4",
			[]deIDsHit{{"DE_PASSPORT", "LM2X4R7T90", v}}},
		{"id card MRZ line 1", "IDD<<T22K917709<<<<<<<<<<<<<<<",
			[]deIDsHit{{"DE_ID_CARD", "T22K917709", v}}},

		// --- KVNR ------------------------------------------------------
		{"kvnr without context", "Mitglied Q482073154 seit 2020",
			[]deIDsHit{{"DE_HEALTH_INSURANCE", "Q482073154", v}}},
		{"kvnr failed checksum", "Versichertennummer: Q482073155", nil},
		{"kvnr vs id card, no context: kvnr", "Nummer M700048120",
			[]deIDsHit{{"DE_HEALTH_INSURANCE", "M700048120", v}}},
		{"kvnr vs id card, id context", "Personalausweis M700048120",
			[]deIDsHit{{"DE_ID_CARD", "M700048120", v}}},
		{"kvnr vs id card, kvnr context", "eGK-Versichertennummer M700048120",
			[]deIDsHit{{"DE_HEALTH_INSURANCE", "M700048120", v}}},

		// --- RVNR ------------------------------------------------------
		{"rvnr compact", "SV-Nummer 65170892W538 liegt vor.",
			[]deIDsHit{{"DE_SOCIAL_SECURITY", "65170892W538", v}}},
		{"rvnr grouped", "Rentenversicherungsnummer 65 170892 W 538",
			[]deIDsHit{{"DE_SOCIAL_SECURITY", "65 170892 W 538", v}}},
		{"rvnr without context", "Nr. 12010190X052", []deIDsHit{{"DE_SOCIAL_SECURITY", "12010190X052", v}}},
		{"rvnr failed checksum", "Rentenversicherungsnummer 65170892W539", nil},

		// --- LANR / BSNR -----------------------------------------------
		{"lanr with context", "LANR 381624401",
			[]deIDsHit{{"DE_LANR", "381624401", v}}},
		{"lanr without context", "Bestellung 381624401 versendet", nil},
		{"lanr failed checksum", "LANR 381624501", nil},
		{"bsnr with context", "BSNR: 721234567",
			[]deIDsHit{{"DE_BSNR", "721234567", cx}}},
		{"bsnr compound context", "Betriebsstättennummer 381234500",
			[]deIDsHit{{"DE_BSNR", "381234500", cx}}},
		{"bsnr invalid region", "BSNR: 041234567", nil},
		{"lanr and bsnr each take the nearest label", "LANR 381624401, BSNR 721234567",
			[]deIDsHit{{"DE_LANR", "381624401", v}, {"DE_BSNR", "721234567", cx}}},
		{"lanr after a phone area code is skipped", "LANR, Tel. 030 381624401", nil},
		{"bsnr after a parenthesised area code is skipped", "Praxis Dr. Weber, BSNR 721234567, (040) 381234567",
			[]deIDsHit{{"DE_BSNR", "721234567", cx}}},
		{"bsnr after a country code is skipped", "Praxis, BSNR 721234567, +49 (40) 381234567",
			[]deIDsHit{{"DE_BSNR", "721234567", cx}}},
		{"lanr after a parenthesised area code is skipped", "LANR 381624401 oder (030) 381624401",
			[]deIDsHit{{"DE_LANR", "381624401", v}}},

		// --- USt-IdNr. -------------------------------------------------
		{"vat valid with context", "Lieferant, USt-IdNr. DE271839468",
			[]deIDsHit{{"DE_VAT_ID", "DE271839468", v}}},
		{"vat valid without context", "Lieferant DE271839468", nil},
		{"vat grouped", "USt-IdNr.: DE 271 839 468",
			[]deIDsHit{{"DE_VAT_ID", "DE 271 839 468", v}}},
		{"vat failed check, context", "USt-IdNr. DE271839469",
			[]deIDsHit{{"DE_VAT_ID", "DE271839469", so}}},
		{"vat failed check, no context", "Artikel DE271839469", nil},

		// --- Steuernummer ----------------------------------------------
		{"tax number slash 2/3/5", "Steuernummer 93/815/42177",
			[]deIDsHit{{"DE_TAX_NUMBER", "93/815/42177", cx}}},
		{"tax number slash 3/4/4", "St.-Nr. 133/8150/4217",
			[]deIDsHit{{"DE_TAX_NUMBER", "133/8150/4217", cx}}},
		{"tax number federal 13", "Steuernummer (ELSTER): 2893081542177",
			[]deIDsHit{{"DE_TAX_NUMBER", "2893081542177", cx}}},
		{"tax number federal 12", "Steuernummer 289381542177",
			[]deIDsHit{{"DE_TAX_NUMBER", "289381542177", cx}}},
		{"tax number bad prefix", "Steuernummer 6181081542177", nil},
		{"tax number 13 without inserted zero", "Steuernummer 2893181542177", nil},
		{"tax number without context", "Ref 93/815/42177", nil},
		{"tax number BW 5/5", "Steuernummer 66815/08156",
			[]deIDsHit{{"DE_TAX_NUMBER", "66815/08156", cx}}},
		{"tax number BY without FFF 3/5", "Steuernummer 815/08152",
			[]deIDsHit{{"DE_TAX_NUMBER", "815/08152", cx}}},
		{"tax number RP before EOSS 2/3/4/1", "Steuernummer 99/815/0815/2",
			[]deIDsHit{{"DE_TAX_NUMBER", "99/815/0815/2", cx}}},
		{"tax number HB spaced", "Steuernummer: 97 123 01233",
			[]deIDsHit{{"DE_TAX_NUMBER", "97 123 01233", cx}}},
		{"tax number HE spaced", "Steuernummer 053 815 08158",
			[]deIDsHit{{"DE_TAX_NUMBER", "053 815 08158", cx}}},
		{"tax number HE spaced without leading 0", "Steuernummer 53 815 08158",
			[]deIDsHit{{"DE_TAX_NUMBER", "53 815 08158", cx}}},
		{"tax number slash bad shape", "Steuernummer 12/2024", nil},
		{"slash phone after a country code", "Finanzamt München +49 089/123/45678", nil},
		{"federal-length phone after a country code", "Finanzamt +49 2893081542177", nil},
		{"spaced phone after country code", "Steuernummer siehe Tel. +49 53 815 08158", nil},
		{"spaced phone after area code in parens", "Steuernummer siehe Tel. (0) 53 815 08158", nil},
		{"spaced phone with extension group", "Steuernummer siehe Tel. 053 815 08158 12", nil},

		// --- KFZ -------------------------------------------------------
		{"kfz", "Kennzeichen: M AB 1234",
			[]deIDsHit{{"DE_KFZ", "M AB 1234", cx}}},
		{"kfz hyphen and suffix", "Fahrzeug B-XY 98E",
			[]deIDsHit{{"DE_KFZ", "B-XY 98E", cx}}},
		{"kfz umlaut district", "Kfz-Kennzeichen TÜ AB 123H",
			[]deIDsHit{{"DE_KFZ", "TÜ AB 123H", cx}}},
		{"kfz without context", "Der BMW X 5 steht hier.", nil},
		{"kfz leading zero", "Kennzeichen M AB 0123", nil},
		{"kfz one-letter district after a name starts after the hyphen", "Kfz-Liste:\nErika Mustermann B-XY 98E",
			[]deIDsHit{{"DE_KFZ", "XY 98E", cx}}},
		{"kfz one-letter district after context words keeps the district", "Kfz-Kennzeichen B-XY 98E",
			[]deIDsHit{{"DE_KFZ", "B-XY 98E", cx}}},
		{"kfz two-letter district after a name keeps the district", "Kennzeichen von Jonas Weber HH-AB 123",
			[]deIDsHit{{"DE_KFZ", "HH-AB 123", cx}}},

		// --- Handelsregister -------------------------------------------
		{"hrb", "Amtsgericht München HRB 123456",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB 123456", cx}}},
		{"hra with suffix", "Registergericht Berlin, HRA 4711 B",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRA 4711 B", cx}}},
		{"hrb nr", "Muster GmbH, HRB Nr. 5555",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB Nr. 5555", cx}}},
		{"hrb nr with colon", "Muster GmbH, HRB Nr.: 5555",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB Nr.: 5555", cx}}},
		{"hrb-nr hyphenated", "Muster GmbH, HRB-Nr. 5555",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB-Nr. 5555", cx}}},
		{"hrb without context", "HRB 123456", nil},
		{"hrb before a town starting with B", "Amtsgericht Bonn HRB 9876 Bonn",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB 9876", cx}}},
		{"hrb before a town starting with an umlaut-B word", "Amtsgericht HRB 9876 Bärstadt",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB 9876", cx}}},
		{"hrb suffix before punctuation", "Amtsgericht Charlottenburg, HRB 12345 B.",
			[]deIDsHit{{"DE_HANDELSREGISTER", "HRB 12345 B", cx}}},

		// --- Führerschein ----------------------------------------------
		{"fuehrerschein valid", "Führerscheinnummer: Q217TKZ83X1",
			[]deIDsHit{{"DE_FUEHRERSCHEIN", "Q217TKZ83X1", v}}},
		{"fuehrerschein failed check", "Führerschein Q217TKZ8301",
			[]deIDsHit{{"DE_FUEHRERSCHEIN", "Q217TKZ8301", so}}},
		{"fuehrerschein without context", "Seriennummer Q217TKZ83X1", nil},
		{"fuehrerschein all digits", "Führerschein 01701234567", nil},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			lang := "de"
			if strings.HasPrefix(c.name, "en: ") {
				lang = "en"
			}
			deIDsExpect(t, lang, c.text, c.want...)
		})
	}
}

// TestDEIDs_Negatives pins shapes that must not be reported even with context words.
func TestDEIDs_Negatives(t *testing.T) {
	t.Parallel()
	const ctx = "Ausweis Reisepass Versichertennummer LANR BSNR USt-IdNr Steuernummer Kennzeichen Amtsgericht Führerschein: "
	negatives := []string{
		// phone numbers
		"Tel. 030 12345678", "Tel.: +49 30 123456789", "Fax 0761/1234567", "Mobil 0170 1234567",
		"(0461) 708 - 223", "+49 (0) 89 123456-78",
		// dates and times
		"am 12.03.1985", "vom 01.01.2024 bis 31.12.2024", "2024-05-17T10:30:00Z", "14:30 Uhr",
		// IBANs and bank data
		"IBAN DE89 3704 0044 0532 0130 00", "IBAN DE89370400440532013000", "BIC COBADEFFXXX",
		// postal codes and cities
		"10115 Berlin", "D-80331 München", "Hauptstraße 12, 50667 Köln",
		// invoices, orders, prices
		"Rechnungsnummer 2024-001234", "Bestellnummer: 1234567890", "Auftrag Nr. 98765",
		"Preis: 1.234,56 EUR", "Summe 99,90 €", "Betrag 12.345.678,90",
		// other countries' IDs and generic identifiers
		"SSN 123-45-6789", "NHS 943 476 5919", "PESEL 44051401359",
		"550e8400-e29b-41d4-a716-446655440000", "ISBN 978-3-16-148410-0",
		// German prose and English text
		"Der Patient wurde am Montag entlassen.", "The quick brown fox jumps over the lazy dog.",
		"Please send the invoice to accounts@example.com by Friday.",
		// hyphenated and path-joined values are left to the recognizer of the whole
		"Akte KV-Q482073154-01", "https://example.org/kunden/Q482073154", "Q482073154@example.org",
		"Az. 10 Ls 296/22",
		// a slash list counts only when every token is an ID
		"381624401/22", "381624401/1234567", "2024/381624401/721234567",
	}
	for _, n := range negatives {
		if got := deIDsAnalyzeAll(t, ctx+n); len(got) != 0 {
			t.Errorf("%q: unexpected findings %+v", n, got)
		}
	}
}

// TestDEIDs_MultibyteOffsets pins byte offsets after multi-byte text.
func TestDEIDs_MultibyteOffsets(t *testing.T) {
	t.Parallel()
	text := "Frau Müller 🙂 (Größe 1,70 m), 東京: Versichertennummer Q482073154, Führerschein Q217TKZ83X1."
	for _, r := range deIDsRecognizers() {
		res, err := r.Analyze(context.Background(), text, nil, "de")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res {
			got := text[f.Start:f.End]
			if got != "Q482073154" && got != "Q217TKZ83X1" {
				t.Errorf("%s: span %q", r.Name(), got)
			}
		}
	}
	got := deIDsAnalyzeAll(t, text)
	if len(got) != 2 {
		t.Fatalf("want 2 findings, got %+v", got)
	}
}

// TestDEIDs_Shape pins names, entity types, languages and context keywords.
func TestDEIDs_Shape(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"DEIDCardRecognizer":          "DE_ID_CARD",
		"DEPassportRecognizer":        "DE_PASSPORT",
		"DESocialSecurityRecognizer":  "DE_SOCIAL_SECURITY",
		"DEHealthInsuranceRecognizer": "DE_HEALTH_INSURANCE",
		"DEVATIDRecognizer":           "DE_VAT_ID",
		"DELANRRecognizer":            "DE_LANR",
		"DEBSNRRecognizer":            "DE_BSNR",
		"DETaxNumberRecognizer":       "DE_TAX_NUMBER",
		"DEKFZRecognizer":             "DE_KFZ",
		"DEHandelsregisterRecognizer": "DE_HANDELSREGISTER",
		"DEFuehrerscheinRecognizer":   "DE_FUEHRERSCHEIN",
	}
	got := map[string]string{}
	for _, r := range deIDsRecognizers() {
		ents := r.SupportedEntities()
		if len(ents) != 1 {
			t.Fatalf("%s: entities %v", r.Name(), ents)
		}
		got[r.Name()] = ents[0]
		if langs := r.SupportedLanguages(); !reflect.DeepEqual(langs, []string{"*"}) {
			t.Errorf("%s: languages %v, want [*]", r.Name(), langs)
		}
		if strings.HasSuffix(r.Name(), "NERRecognizer") {
			t.Errorf("%s: pattern recognizer must not carry the NER suffix", r.Name())
		}
		cp, ok := r.(analyzer.ContextProvider)
		if !ok || len(cp.ContextKeywords()[ents[0]]) == 0 {
			t.Errorf("%s: no context keywords for %s", r.Name(), ents[0])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("German ID set\n got  %v\n want %v", got, want)
	}
}

func TestDEIDs_Lower(t *testing.T) {
	t.Parallel()
	in := "FÜHRERSCHEIN Ärzte ÖL straße 東京 İ"
	out := deIDsLower(in)
	if len(out) != len(in) {
		t.Fatalf("length changed: %d -> %d", len(in), len(out))
	}
	if !strings.HasPrefix(out, "führerschein ärzte öl straße 東京") {
		t.Errorf("got %q", out)
	}
}

// TestDEIDs_KFZEntityFilter pins the full plate span when PERSON is not requested.
func TestDEIDs_KFZEntityFilter(t *testing.T) {
	t.Parallel()
	text := "Kfz-Liste:\nErika Mustermann B-XY 98E"
	for _, tc := range []struct {
		entities []string
		want     string
	}{
		{nil, "XY 98E"},
		{[]string{"DE_KFZ"}, "B-XY 98E"},
		{[]string{"de_kfz", "EMAIL_ADDRESS"}, "B-XY 98E"},
		{[]string{"DE_KFZ", "PERSON"}, "XY 98E"},
	} {
		res, err := NewDEKFZRecognizer().Analyze(context.Background(), text, tc.entities, "de")
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 1 || text[res[0].Start:res[0].End] != tc.want {
			t.Errorf("entities %v: got %+v, want one span %q", tc.entities, res, tc.want)
		}
	}
}

// TestDEIDs_InURL: with URL requested, an ID in a URL query or fragment is one
// finding over the URL under the ID's type; without, the ID alone.
func TestDEIDs_InURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text, id, url string
	}{
		{"Profil: https://kasse.example.de/u/profil?kvnr=Q482073154&geb=12081964", "Q482073154",
			"https://kasse.example.de/u/profil?kvnr=Q482073154&geb=12081964"},
		{"See https://shop.example.com/orders?vat=DE271839468&customer=jane.doe", "DE271839468",
			"https://shop.example.com/orders?vat=DE271839468&customer=jane.doe"},
		{"Link https://example.de/svnr?nr=65170892W538&name=Erika", "65170892W538", "https://example.de/svnr?nr=65170892W538&name=Erika"},
		{"Ausweis-Scan: https://cdn.example.de/scan#CF7GH3K2M0", "CF7GH3K2M0", "https://cdn.example.de/scan#CF7GH3K2M0"},
		{"Versichertennummer (www.example.de/?id=Q482073154)", "Q482073154", "www.example.de/?id=Q482073154"},
		// urlRE stops before '#' after a bare www host: the ID stands alone.
		{"Versichertennummer WWW.x.de#Q482073154 c", "Q482073154", ""},
	} {
		for _, entities := range [][]string{nil, {"url", "DE_HEALTH_INSURANCE", "DE_VAT_ID", "DE_SOCIAL_SECURITY", "DE_ID_CARD"}, {"DE_HEALTH_INSURANCE", "DE_VAT_ID", "DE_SOCIAL_SECURITY", "DE_ID_CARD"}} {
			want := tc.id
			if tc.url != "" && (entities == nil || entities[0] == "url") {
				want = tc.url
			}
			var got []string
			for _, r := range deIDsRecognizers() {
				res, err := r.Analyze(context.Background(), tc.text, entities, "de")
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range res {
					got = append(got, f.EntityType+" "+tc.text[f.Start:f.End])
				}
			}
			if len(got) != 1 || !strings.HasSuffix(got[0], " "+want) {
				t.Errorf("%q entities %v: got %q, want one finding %q", tc.text, entities, got, want)
			}
		}
	}
}
