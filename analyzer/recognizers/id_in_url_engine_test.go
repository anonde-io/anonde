package recognizers_test

import (
	"context"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/anonymizer"
	"github.com/anonde-io/anonde/anonymizer/operators"
)

// idInLinkCase is an ID inside a URL or e-mail address (link).
type idInLinkCase struct {
	name, lang, text, idType, id, link string
}

func (c idInLinkCase) linkType() string {
	if strings.Contains(c.link, "@") && !strings.Contains(c.link, "/") {
		return "EMAIL_ADDRESS"
	}
	return "URL"
}

// idInLinkCases are IDs from checksum-validated recognizers, which win over the
// link at any score.
var idInLinkCases = []idInLinkCase{
	{"ABA number in a URL path", "en", "ABA lookup https://bank.example/routing/019174008 today", "ABA_ROUTING_NUMBER", "019174008", "https://bank.example/routing/019174008"},
	{"CA SIN in a URL path", "en", "SIN lookup https://hr.example.ca/employees/712345677/profile", "CA_SIN", "712345677", "https://hr.example.ca/employees/712345677/profile"},
	{"CA SIN in an e-mail", "en", "SIN on file: 712345677@hr.example.ca", "CA_SIN", "712345677", "712345677@hr.example.ca"},
	{"ZA ID in a URL query", "en", "ID number https://x.example.com/p?id=8001015009087", "ZA_ID_NUMBER", "8001015009087", "https://x.example.com/p?id=8001015009087"},
	{"DE KVNR in a URL query", "de", "Versichertennummer https://kasse.example.de/u/profil?kvnr=Q482073154&x=1", "DE_HEALTH_INSURANCE", "Q482073154", "https://kasse.example.de/u/profil?kvnr=Q482073154&x=1"},
	{"DE KVNR in a URL path", "de", "Versichertennummer https://example.org/kunden/Q482073154", "DE_HEALTH_INSURANCE", "Q482073154", "https://example.org/kunden/Q482073154"},
	{"DE KVNR in an e-mail", "de", "Versichertennummer Q482073154@example.de", "DE_HEALTH_INSURANCE", "Q482073154", "Q482073154@example.de"},
}

// idInLinkOtherCases are IDs from recognizers without a checksum that drops a
// candidate (UK/US, intl A, intl B with the South African phone, the labelled
// German numbers). They compete with the link by score.
var idInLinkOtherCases = []idInLinkCase{
	{"UK passport in a URL", "en", "Passport scan (www.example.com/p?id=123456789)", "UK_PASSPORT", "123456789", "www.example.com/p?id=123456789"},
	{"UK passport in an e-mail", "en", "Passport 123456789@example.co.uk", "UK_PASSPORT", "123456789", "123456789@example.co.uk"},
	{"ES passport in an e-mail", "es", "pasaporte XDA123456@example.com", "ES_PASSPORT", "XDA123456", "XDA123456@example.com"},
	{"PH TIN in an e-mail", "en", "TIN 123456789@example.com", "PH_TIN", "123456789", "123456789@example.com"},
	{"PH UMID in a URL path", "en", "Verify https://member.example.ph/umid/u/0028-4829031-5", "PH_UMID", "0028-4829031-5", "https://member.example.ph/umid/u/0028-4829031-5"},
	{"ZA phone in a URL", "de", "WhatsApp: https://wa.me/27831234567?text=Hallo%20Anna%20Schmidt", "PHONE_NUMBER", "27831234567", "https://wa.me/27831234567?text=Hallo%20Anna%20Schmidt"},
	{"ZA phone in an e-mail", "en", "Phone 0831234567@sms.example.co.za", "PHONE_NUMBER", "0831234567", "0831234567@sms.example.co.za"},
	{"customer number in a URL", "de", "Link: https://shop.example.de/konto?kd=KD-6556039", "ID", "KD-6556039", "https://shop.example.de/konto?kd=KD-6556039"},
	{"customer number in an e-mail", "de", "Kunde KD-6556039@example.de", "ID", "KD-6556039", "KD-6556039@example.de"},
	{"labelled KVNR in a URL", "de", "Link: https://kasse.example.de/u?kvnr=Q482073155&iban=DE89370400440532013000", "ID", "Q482073155", "https://kasse.example.de/u?kvnr=Q482073155&iban=DE89370400440532013000"},
}

func idInLinkAnalyze(t *testing.T, lang, text string, entities []string) []analyzer.RecognizerResult {
	t.Helper()
	return idInLinkAnalyzeCfg(t, lang, text, entities, true)
}

func idInLinkAnalyzeCfg(t *testing.T, lang, text string, entities []string, removeConflicts bool) []analyzer.RecognizerResult {
	t.Helper()
	res, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language: lang, ScoreThreshold: 0.3, RemoveConflicts: removeConflicts, Entities: entities,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func idInLinkAnonymize(t *testing.T, text string, res []analyzer.RecognizerResult, ops anonymizer.OperatorMap) string {
	t.Helper()
	out, err := anonymizer.NewAnonymizerEngine().Anonymize(text, res, anonymizer.Config(ops))
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

func idInLinkDescribe(text string, res []analyzer.RecognizerResult) string {
	var b strings.Builder
	for _, r := range res {
		b.WriteString(r.EntityType + " " + `"` + text[r.Start:r.End] + `" `)
	}
	return b.String()
}

// TestIDInLink_OwnSpan: with no entity list the ID is one finding on its own
// span and the rest of the link stays URL or EMAIL_ADDRESS.
func TestIDInLink_OwnSpan(t *testing.T) {
	for _, c := range idInLinkCases {
		t.Run(c.name, func(t *testing.T) {
			res := idInLinkAnalyze(t, c.lang, c.text, nil)
			ls := strings.Index(c.text, c.link)
			is := strings.Index(c.text, c.id)
			le, ie := ls+len(c.link), is+len(c.id)
			own := false
			for _, r := range res {
				if r.Start == is && r.End == ie && r.EntityType == c.idType {
					own = true
					continue
				}
				if r.Start < ie && r.End > is {
					t.Errorf("%s %q overlaps the ID", r.EntityType, c.text[r.Start:r.End])
				}
				if r.Start < le && r.End > ls && r.EntityType != c.linkType() {
					t.Errorf("%s %q in the link", r.EntityType, c.text[r.Start:r.End])
				}
			}
			if !own {
				t.Errorf("no %s finding on %q; got %s", c.idType, c.id, idInLinkDescribe(c.text, res))
			}
			for i := ls; i < le; i++ {
				if i >= is && i < ie {
					continue
				}
				covered := false
				for _, r := range res {
					covered = covered || (r.Start <= i && i < r.End && r.EntityType == c.linkType())
				}
				if !covered {
					t.Errorf("byte %d (%q) of the link is not %s; got %s", i, c.text[i], c.linkType(), idInLinkDescribe(c.text, res))
					break
				}
			}
		})
	}
}

// TestIDInLink_Operators: with URL and EMAIL_ADDRESS kept in clear no ID byte
// survives, and a mask on the ID type touches only the ID.
func TestIDInLink_Operators(t *testing.T) {
	for _, c := range idInLinkCases {
		t.Run(c.name, func(t *testing.T) {
			res := idInLinkAnalyze(t, c.lang, c.text, nil)
			ls := strings.Index(c.text, c.link)
			is := strings.Index(c.text, c.id)
			before, after := c.text[ls:is], c.text[is+len(c.id):ls+len(c.link)]

			kept := idInLinkAnonymize(t, c.text, res, anonymizer.OperatorMap{"URL": &operators.Keep{}, "EMAIL_ADDRESS": &operators.Keep{}})
			if want := before + "<" + c.idType + ">" + after; !strings.Contains(kept, want) || strings.Contains(kept, c.id) {
				t.Errorf("URL and EMAIL_ADDRESS kept: got %q, want it to hold %q", kept, want)
			}

			masked := idInLinkAnonymize(t, c.text, res, anonymizer.OperatorMap{c.idType: &operators.Mask{}})
			want := strings.Repeat("*", utf8.RuneCountInString(c.id))
			if before != "" {
				want = "<" + c.linkType() + ">" + want
			}
			if after != "" {
				want += "<" + c.linkType() + ">"
			}
			if !strings.Contains(masked, want) {
				t.Errorf("%s masked: got %q, want it to hold %q", c.idType, masked, want)
			}
		})
	}
}

// TestIDInLink_OtherIDCompetesByScore: a recognizer without a dropping
// checksum still reports an ID in a link on its own span, the ID wins over the
// link only when it outscores it, and default operators leave no letter or
// digit of the link in clear either way.
func TestIDInLink_OtherIDCompetesByScore(t *testing.T) {
	for _, c := range idInLinkOtherCases {
		t.Run(c.name, func(t *testing.T) {
			ls := strings.Index(c.text, c.link)
			is := strings.Index(c.text, c.id)
			le, ie := ls+len(c.link), is+len(c.id)
			idScore, linkScore := -1.0, -1.0
			for _, r := range idInLinkAnalyzeCfg(t, c.lang, c.text, nil, false) {
				switch {
				case r.Start == is && r.End == ie && r.EntityType == c.idType:
					idScore = max(idScore, r.Score)
				case r.Start <= is && ie <= r.End && r.EntityType == c.linkType():
					linkScore = max(linkScore, r.Score)
				}
			}
			if idScore < 0 || linkScore < 0 {
				t.Fatalf("raw findings: %s score %.2f, %s score %.2f", c.idType, idScore, c.linkType(), linkScore)
			}
			res := idInLinkAnalyze(t, c.lang, c.text, nil)
			own := false
			for _, r := range res {
				own = own || (r.Start == is && r.End == ie && r.EntityType == c.idType)
			}
			if want := idScore > linkScore; own != want {
				t.Errorf("%s %.2f in %s %.2f: own finding %v, want %v; got %s", c.idType, idScore, c.linkType(), linkScore, own, want, idInLinkDescribe(c.text, res))
			}
			for i := ls; i < le; i++ {
				if r, _ := utf8.DecodeRuneInString(c.text[i:]); !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					continue
				}
				covered := false
				for _, r := range res {
					covered = covered || (r.Start <= i && i < r.End)
				}
				if !covered {
					t.Fatalf("byte %d (%q) of the link is not covered; got %s", i, c.text[i], idInLinkDescribe(c.text, res))
				}
			}
			if out := idInLinkAnonymize(t, c.text, res, nil); strings.Contains(out, c.id) {
				t.Errorf("default operators: %q left in %q", c.id, out)
			}
		})
	}
}

// TestIDInLink_ReviewRepros pins the leaks found in review of the earlier
// design, which reported an ID and the link around it as one finding.
func TestIDInLink_ReviewRepros(t *testing.T) {
	anon := func(lang, text string, ops anonymizer.OperatorMap) string {
		t.Helper()
		return idInLinkAnonymize(t, text, idInLinkAnalyze(t, lang, text, nil), ops)
	}
	absent := func(out string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if strings.Contains(out, p) {
				t.Errorf("%q left in %q", p, out)
			}
		}
	}

	// A phone operator never applies to the e-mail address next to it.
	phoneMask := anonymizer.OperatorMap{"PHONE_NUMBER": &operators.Mask{CharsToMask: 12, FromEnd: true}}
	syn := anonymizer.OperatorMap{"*": &operators.Synthesize{}}
	for _, lang := range []string{"en", "de"} {
		absent(anon(lang, "Tel. 030 1234567-anna.mueller@praxis.de", phoneMask), "1234567", "anna", "mueller", "praxis")
		absent(anon(lang, "+27831234567@example.co.za", phoneMask), "27831234567", "example")
		// Synthesize: the phone generator keeps letters, so it must not get
		// the link's letters.
		absent(anon(lang, "Tel. 030 1234567-anna.mueller@praxis.de", syn), "1234567", "anna", "mueller", "praxis")
		absent(anon(lang, "WhatsApp: https://wa.me/27831234567?text=Hallo%20Anna%20Schmidt", syn), "27831234567", "wa.me", "Anna", "Schmidt")
	}

	// A mask on the ID type touches only the ID's bytes.
	sin := anon("en", "SIN lookup https://hr.example.ca/employees/712345677/profile",
		anonymizer.OperatorMap{"CA_SIN": &operators.Mask{CharsToMask: 5}})
	if !strings.Contains(sin, "<URL>*****5677<URL>") {
		t.Errorf("CA_SIN masked: got %q", sin)
	}

	// A detect-only type keeps only its own bytes: a weaker ID in a URL
	// stays inside the URL, a validated one keeps its span.
	keepID := anonymizer.OperatorMap{"ID": &operators.Keep{}, "DE_HEALTH_INSURANCE": &operators.Keep{}}
	if got := anon("de", "Link: https://shop.example.de/konto?kd=KD-6556039", keepID); got != "Link: <URL>" {
		t.Errorf("ID kept: got %q", got)
	}
	if got := anon("de", "Link: https://example.org/kunden/Q482073154", keepID); got != "Link: <URL>Q482073154" {
		t.Errorf("DE_HEALTH_INSURANCE kept: got %q", got)
	}

	// A weak match in an e-mail address does not split it, so an operator
	// that keeps the match's type shows nothing of the address.
	for _, lang := range []string{"en", "it"} {
		out := anon(lang, "mail tabonkoung@tutanota.com", anonymizer.OperatorMap{
			"*": &operators.Keep{}, "EMAIL_ADDRESS": &operators.Replace{},
		})
		absent(out, "tabonkoung", "tutanota")
	}

	// Other findings in the link (the IBAN) never hand a validated ID to the
	// URL.
	keepURL := anonymizer.OperatorMap{"URL": &operators.Keep{}}
	absent(anon("de", "Link: https://kasse.example.de/u?kvnr=Q482073154&iban=DE89370400440532013000", keepURL),
		"Q482073154", "DE89370400440532013000")

	// The context keyword inside the URL still raises the UMID.
	absent(anon("en", "Verify https://member.example.ph/umid/u/0028-4829031-5", keepURL), "0028-4829031-5")

	// An ID deep in a long tracking URL.
	long := "UMID https://t.example.ph/c?utm=" + strings.Repeat("x", 300) + "&umid=0028-4829031-5"
	absent(anon("en", long, keepURL), "0028-4829031-5")

	// Requests that name only the ID type.
	for _, c := range []struct{ lang, text, entity, id string }{
		{"de", "Versichertennummer https://example.org/kunden/Q482073154", "DE_HEALTH_INSURANCE", "Q482073154"},
		{"en", "SIN on file: 712345677@hr.example.ca", "CA_SIN", "712345677"},
		{"es", "pasaporte XDA123456@example.com", "ES_PASSPORT", "XDA123456"},
	} {
		res := idInLinkAnalyze(t, c.lang, c.text, []string{c.entity})
		if len(res) != 1 || c.text[res[0].Start:res[0].End] != c.id || res[0].EntityType != c.entity {
			t.Errorf("%q, entities [%s]: got %s", c.text, c.entity, idInLinkDescribe(c.text, res))
		}
	}

	// Two postcodes in one URL: no panic, the cued one is found.
	pc := "postcode https://maps.example.com/r?a=SW1A1AA&p=" + strings.Repeat("x", 120) + "&b=EC1A1BB"
	res := idInLinkAnalyze(t, "en", pc, []string{"POSTAL_CODE"})
	if len(res) != 1 || pc[res[0].Start:res[0].End] != "SW1A1AA" {
		t.Errorf("%q: got %s", pc, idInLinkDescribe(pc, res))
	}
}
