package recognizers_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// Test helpers. Every ID is synthetic, with check digits computed independently
// of the code under test.

// intlaTestLuhn returns body + its Luhn check digit.
func intlaTestLuhn(body string) string {
	sum := 0
	for i := 0; i < len(body); i++ {
		d := int(body[len(body)-1-i] - '0')
		if i%2 == 0 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return body + fmt.Sprint((10-sum%10)%10)
}

// intlaTestTCKN returns a nine-digit body + both TCKN check digits.
func intlaTestTCKN(body string) string {
	odd, even := 0, 0
	for i := 0; i < 9; i++ {
		if i%2 == 0 {
			odd += int(body[i] - '0')
		} else {
			even += int(body[i] - '0')
		}
	}
	d10 := ((7*odd-even)%10 + 10) % 10
	return body + fmt.Sprint(d10) + fmt.Sprint((odd+even+d10)%10)
}

// intlaTestTNIN returns a twelve-digit body + the TNIN check digit.
func intlaTestTNIN(body string) string {
	sum := 0
	for i := 0; i < 12; i++ {
		sum += (13 - i) * int(body[i]-'0')
	}
	return body + fmt.Sprint((11-sum%11)%10)
}

// intlaTestGSTIN returns a fourteen-character body + its Luhn mod 36 check.
func intlaTestGSTIN(body string) string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sum := 0
	for i := 0; i < len(body); i++ {
		v := strings.IndexByte(alphabet, body[len(body)-1-i])
		if i%2 == 0 {
			v *= 2
		}
		sum += v/36 + v%36
	}
	return body + string(alphabet[(36-sum%36)%36])
}

// intlaTestBump returns id with its last character changed, which breaks every
// check digit used here.
func intlaTestBump(id string) string {
	last := id[len(id)-1]
	switch {
	case last == '9':
		last = '0'
	case last == 'Z':
		last = 'A'
	default:
		last++
	}
	return id[:len(id)-1] + string(last)
}

// intlaTestSpans runs rec on text under "en" and returns each finding's
// surface.
func intlaTestSpans(t *testing.T, rec analyzer.EntityRecognizer, text string) []string {
	t.Helper()
	return intlaTestSpansIn(t, rec, "en", text)
}

// intlaTestSpansIn is intlaTestSpans under request language lang.
func intlaTestSpansIn(t *testing.T, rec analyzer.EntityRecognizer, lang, text string) []string {
	t.Helper()
	res, err := rec.Analyze(context.Background(), text, nil, lang)
	if err != nil {
		t.Fatalf("Analyze(%q): %v", text, err)
	}
	var out []string
	for _, r := range res {
		if r.Start < 0 || r.End > len(text) || r.Start >= r.End {
			t.Fatalf("Analyze(%q): bad span [%d,%d)", text, r.Start, r.End)
		}
		if r.RecognizerName != rec.Name() {
			t.Fatalf("Analyze(%q): finding %+v does not carry the recognizer's name", text, r)
		}
		if r.EntityType != rec.SupportedEntities()[0] {
			// A wider finding of another entity, such as an Indian registration around a plate.
			out = append(out, r.EntityType+" "+text[r.Start:r.End])
			continue
		}
		out = append(out, text[r.Start:r.End])
	}
	return out
}

// intlaTestCase is one row of a recognizer table: want is the exact
// surviving span, "" for no finding. A finding of another entity reads
// "ENTITY span".
type intlaTestCase struct {
	name string
	text string
	want string
}

func intlaTestRun(t *testing.T, rec analyzer.EntityRecognizer, cases []intlaTestCase) {
	t.Helper()
	intlaTestRunIn(t, rec, "en", cases)
}

// intlaTestRunIn is intlaTestRun under request language lang.
func intlaTestRunIn(t *testing.T, rec analyzer.EntityRecognizer, lang string, cases []intlaTestCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(lang+"/"+tc.name, func(t *testing.T) {
			got := intlaTestSpansIn(t, rec, lang, tc.text)
			switch {
			case tc.want == "" && len(got) != 0:
				t.Errorf("%q: want no finding, got %q", tc.text, got)
			case tc.want != "" && (len(got) != 1 || got[0] != tc.want):
				t.Errorf("%q: want exactly %q, got %q", tc.text, tc.want, got)
			}
		})
	}
}

// intlaTestScore returns the score of the single finding rec reports on
// text under "en".
func intlaTestScore(t *testing.T, rec analyzer.EntityRecognizer, text string) float64 {
	t.Helper()
	return intlaTestScoreIn(t, rec, "en", text)
}

// intlaTestScoreIn is intlaTestScore under request language lang.
func intlaTestScoreIn(t *testing.T, rec analyzer.EntityRecognizer, lang, text string) float64 {
	t.Helper()
	res, _ := rec.Analyze(context.Background(), text, nil, lang)
	if len(res) != 1 {
		t.Fatalf("%q: want one finding, got %d", text, len(res))
	}
	return res[0].Score
}

// intlaRecognizers returns every recognizer of parity_intl_a.go.
func intlaRecognizers() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		recognizers.NewCASINRecognizer(),
		recognizers.NewCAPostalCodeRecognizer(),
		recognizers.NewSEPersonnummerRecognizer(),
		recognizers.NewSEOrganisationsnummerRecognizer(),
		recognizers.NewTRNationalIDRecognizer(),
		recognizers.NewTRLicensePlateRecognizer(),
		recognizers.NewTHTNINRecognizer(),
		recognizers.NewESPassportRecognizer(),
		recognizers.NewINGSTINRecognizer(),
	}
}

func TestParityIntlA_Recognizers(t *testing.T) {
	want := map[string]string{
		"CASINRecognizer":                 "CA_SIN",
		"CAPostalCodeRecognizer":          "POSTAL_CODE",
		"SEPersonnummerRecognizer":        "SE_PERSONNUMMER",
		"SEOrganisationsnummerRecognizer": "SE_ORGANISATIONSNUMMER",
		"TRNationalIDRecognizer":          "TR_NATIONAL_ID",
		"TRLicensePlateRecognizer":        "TR_LICENSE_PLATE",
		"THTNINRecognizer":                "TH_TNIN",
		"ESPassportRecognizer":            "ES_PASSPORT",
		"INGSTINRecognizer":               "IN_GSTIN",
	}
	recs := intlaRecognizers()
	if len(recs) != len(want) {
		t.Fatalf("intlaRecognizers returns %d recognizers, want %d", len(recs), len(want))
	}
	for _, r := range recs {
		ent, ok := want[r.Name()]
		if !ok {
			t.Errorf("unexpected recognizer %q", r.Name())
			continue
		}
		delete(want, r.Name())
		if got := r.SupportedEntities(); len(got) != 1 || got[0] != ent {
			t.Errorf("%s: entities %v, want [%s]", r.Name(), got, ent)
		}
		if got := r.SupportedLanguages(); len(got) != 1 || got[0] != "*" {
			t.Errorf("%s: languages %v, want [*]", r.Name(), got)
		}
		// Scores are final: the engine boost must not move them (see
		// intlaRecognizer), so none of them may be a ContextProvider.
		if _, ok := r.(analyzer.ContextProvider); ok {
			t.Errorf("%s implements analyzer.ContextProvider; its scores would be boosted", r.Name())
		}
	}
	if len(want) != 0 {
		t.Errorf("missing recognizers: %v", want)
	}
}

// TestParityIntlA_ScoresOnGrid pins scores to the 0.05 grid; an off-grid score
// would look NER-attributable to the bench canary.
func TestParityIntlA_ScoresOnGrid(t *testing.T) {
	texts := []string{
		"SIN: " + intlaTestLuhn("71234567"),
		"Toronto ON M5V 3L9", "postal code: M5V 3L9",
		"Kund " + intlaTestLuhn("730417562")[:6] + "-" + intlaTestLuhn("730417562")[6:],
		"personnummer " + intlaTestLuhn("730417562"),
		"orgnr " + intlaTestLuhn("556123456"),
		"TCKN " + intlaTestTCKN("234567891"),
		"plaka 34 ABC 123",
		"Thai ID " + intlaTestTNIN("310100123456"),
		"pasaporte XDA123456",
		"GSTIN " + intlaTestGSTIN("27ABCPK1234F1Z"),
	}
	for _, rec := range intlaRecognizers() {
		for _, text := range texts {
			res, _ := rec.Analyze(context.Background(), text, nil, "en")
			for _, r := range res {
				if g := r.Score * 20; g-float64(int(g+0.5)) > 1e-9 || float64(int(g+0.5))-g > 1e-9 {
					t.Errorf("%s on %q: score %v is off the 0.05 grid", rec.Name(), text, r.Score)
				}
			}
		}
	}
}

// TestParityIntlA_ContextWindow covers the shared gate: keyword prefixes,
// case-sensitive acronyms, the window edge, and rune (not byte) distance.
func TestParityIntlA_ContextWindow(t *testing.T) {
	sin := intlaTestLuhn("71234567")
	rec := recognizers.NewCASINRecognizer()
	intlaTestRun(t, rec, []intlaTestCase{
		{"acronym SIN", "SIN: " + sin, sin},
		{"acronym after", sin + " (SIN)", sin},
		{"lower-case sin is Spanish 'without'", "sin embargo " + sin, ""},
		{"acronym NAS", "NAS " + sin, sin},
		{"lower-case nas is Portuguese", "nas contas " + sin, ""},
		{"keyword phrase", "Social Insurance Number " + sin, sin},
		{"keyword inflected (prefix match)", "numéro d'assurance sociale: " + sin, sin},
		{"keyword glued to a word does not count", "antisocial insurance " + sin, ""},
		{"no keyword", "Order " + sin + " shipped", ""},
		{"keyword out of window", "SIN" + strings.Repeat(" x", 40) + " " + sin, ""},
	})
}

// TestParityIntlA_EngineOverlaps pins who wins when a finding overlaps another
// recognizer's. Each row runs 25 times so an exact tie would show as flapping.
//
// Rule: never outscore an existing checksum recognizer (1.0), so a span it
// claims is not relabelled; format-only overlaps are outscored.
func TestParityIntlA_EngineOverlaps(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	pnr := intlaTestLuhn("730417562")
	cases := []struct {
		name, text, span, want string
	}{
		{"CA SIN beats US driver licence (0.60)", "SIN: 712345677", "712345677", "CA_SIN"},
		{"AU TFN keeps a span that is also a valid SIN", "SIN: 123456782", "123456782", "AU_TFN"},
		{"AU ACN keeps a span that is also a valid SIN", "SIN: 526018155", "526018155", "AU_ACN"},
		{"PL PESEL keeps a span that is also a valid TCKN", "TC Kimlik No: 30000000182", "30000000182", "PL_PESEL"},
		{"TCKN beats nothing else", "TC Kimlik No: " + intlaTestTCKN("234567891"), intlaTestTCKN("234567891"), "TR_NATIONAL_ID"},
		{"KR RRN keeps a span that is also a valid TNIN", "Thai ID 3101040004818", "3101040004818", "KR_RRN"},
		{"TNIN beats DE clinical / RO CNP ID (0.85)", "Thai ID " + intlaTestTNIN("310100123456"), intlaTestTNIN("310100123456"), "TH_TNIN"},
		{"SE personnummer beats DE clinical ID (0.85)", "Personnummer: " + pnr, pnr, "SE_PERSONNUMMER"},
		{"ES passport beats US driver licence (0.60) on AA999999", "Pasaporte: XD123456", "XD123456", "ES_PASSPORT"},
		{"TR plate tail never displaces an IN registration", "license plate MH 12 AB 1234", "MH 12 AB 1234", "IN_VEHICLE_REGISTRATION"},
		{"ES passport inside a URL covers the URL", "Upload your passport scan: https://portal.example.com/passport/ABC123456/details?lang=en", "https://portal.example.com/passport/ABC123456/details?lang=en", "ES_PASSPORT"},
		{"CA SIN inside a URL covers the URL", "SIN lookup https://hr.example.ca/employees/712345677/profile", "https://hr.example.ca/employees/712345677/profile", "CA_SIN"},
		{"CA postal code inside a URL covers the URL", "postal code https://geo.example.com/ca/M5V3L9/map", "https://geo.example.com/ca/M5V3L9/map", "POSTAL_CODE"},
		{"ES passport inside a bracketed www URL covers the URL", "Upload your passport scan: (www.example.com/passport/ABC123456)", "www.example.com/passport/ABC123456", "ES_PASSPORT"},
		{"ID behind a dialling prefix covers the prefix", "personnummer +46 " + pnr[:6] + "-" + pnr[6:], "+46 " + pnr[:6] + "-" + pnr[6:], "SE_PERSONNUMMER"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := strings.Index(tc.text, tc.span)
			if start < 0 {
				t.Fatalf("span %q not in %q", tc.span, tc.text)
			}
			end := start + len(tc.span)
			first := ""
			for run := 0; run < 25; run++ {
				res, err := eng.Analyze(context.Background(), tc.text, analyzer.AnalysisConfig{
					Language: "en", RemoveConflicts: true, ScoreThreshold: 0.3,
				})
				if err != nil {
					t.Fatal(err)
				}
				got := ""
				for _, r := range res {
					if r.Start < end && r.End > start {
						if r.Start > start || r.End < end {
							t.Fatalf("%q: winner %s [%d,%d) does not cover %q [%d,%d)", tc.text, r.EntityType, r.Start, r.End, tc.span, start, end)
						}
						got = r.EntityType
					}
				}
				if run == 0 {
					first = got
				} else if got != first {
					t.Fatalf("%q: resolution flips between runs (%s vs %s): exact tie", tc.text, first, got)
				}
			}
			if first != tc.want {
				t.Errorf("%q: %q resolves to %q, want %q", tc.text, tc.span, first, tc.want)
			}
		})
	}
}

// TestParityIntlA_EngineCoversUnderRequestFilters checks a raised threshold or
// an entity list never leaves an ID, or the URL or registration around it,
// unredacted.
func TestParityIntlA_EngineCoversUnderRequestFilters(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	url := "https://portal.example.com/passport/ABC123456/details?lang=en"
	sin := intlaTestLuhn("71234567")
	tckn := intlaTestTCKN("234567891")
	pnr := intlaTestLuhn("811228987")
	cases := []struct {
		name, text, span string
		threshold        float64
		entities         []string
	}{
		{"URL around a passport at threshold 0.7", "Upload your passport scan: " + url, url, 0.7, nil},
		{"URL around a SIN at threshold 0.7", "SIN lookup https://hr.example.ca/employees/" + sin + "/profile", "https://hr.example.ca/employees/" + sin + "/profile", 0.7, nil},
		{"URL around a passport, lower-case entities", "Upload your passport scan: " + url, url, 0.3, []string{"url", "es_passport"}},
		{"plate after a two-letter word at threshold 0.6", "The Turkish plate is 34 AB 1234.", "34 AB 1234", 0.6, nil},
		{"plate after TR, plates only", "plate number TR 34 AB 1234", "34 AB 1234", 0.3, []string{"TR_LICENSE_PLATE"}},
		{"personnummer behind 0046", "personnummer 0046 " + pnr[:6] + "-" + pnr[6:], "0046 " + pnr[:6] + "-" + pnr[6:], 0.3, nil},
		{"TCKN behind 0090 at threshold 0.6", "TCKN 0090 " + tckn, "0090 " + tckn, 0.6, nil},
		{"SIN joined to its label at threshold 0.7", "SIN-" + sin, sin, 0.7, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := strings.Index(tc.text, tc.span)
			end := start + len(tc.span)
			res, err := eng.Analyze(context.Background(), tc.text, analyzer.AnalysisConfig{
				Language: "en", RemoveConflicts: true, ScoreThreshold: tc.threshold, Entities: tc.entities,
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range res {
				if r.Start <= start && r.End >= end {
					return
				}
			}
			t.Errorf("%q: no finding covers %q; got %+v", tc.text, tc.span, res)
		})
	}
}

// TestParityIntlA_EngineMultibyteOffsets checks spans land on the right bytes
// after multi-byte text (umlauts, CJK, emoji, Thai) in the full engine.
func TestParityIntlA_EngineMultibyteOffsets(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	pnr := intlaTestLuhn("730417562")
	tnin := intlaTestTNIN("310100123456")
	gstin := intlaTestGSTIN("27ABCPK1234F1Z")
	cases := []struct{ text, id, want string }{
		{"Müller 🙂 東京 personnummer " + pnr[:6] + "-" + pnr[6:] + " ✓", pnr[:6] + "-" + pnr[6:], "SE_PERSONNUMMER"},
		{"เลขประจำตัวประชาชน " + tnin + " ครับ", tnin, "TH_TNIN"},
		{"Grüße 🙂 GSTIN: " + gstin + " — Straße", gstin, "IN_GSTIN"},
		{"Çağrı'nın TC Kimlik No: " + intlaTestTCKN("234567891") + " ğüşıöç", intlaTestTCKN("234567891"), "TR_NATIONAL_ID"},
	}
	for _, tc := range cases {
		res, err := eng.Analyze(context.Background(), tc.text, analyzer.AnalysisConfig{Language: "en", RemoveConflicts: true})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range res {
			if r.EntityType == tc.want {
				found = true
				if got := tc.text[r.Start:r.End]; got != tc.id {
					t.Errorf("%q: %s span %q, want %q", tc.text, tc.want, got, tc.id)
				}
			}
		}
		if !found {
			t.Errorf("%q: no %s finding in %+v", tc.text, tc.want, res)
		}
	}
}
