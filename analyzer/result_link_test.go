package analyzer

import (
	"math/rand"
	"reflect"
	"testing"
)

// Tests for the link rule of RemoveConflicts: a finding from a checksum-
// validated recognizer over part of a URL or EMAIL_ADDRESS finding wins it, and
// the rest of the link stays a link. Any other finding competes by score.

func linkFinding(start, end int, score float64, entity, recognizer string) RecognizerResult {
	return RecognizerResult{Start: start, End: end, Score: score, EntityType: entity, RecognizerName: recognizer}
}

// linkSpans renders findings on text as "TYPE:surface".
func linkSpans(text string, rs []RecognizerResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.EntityType+":"+text[r.Start:r.End])
	}
	return out
}

func TestShouldReplace_ValidatedOverLinkWins(t *testing.T) {
	url := linkFinding(10, 50, 0.95, "URL", "URLRecognizer")
	email := linkFinding(4, 30, 1.0, "EMAIL_ADDRESS", "EmailRecognizer")
	cases := []struct {
		name        string
		link, other RecognizerResult
		otherWins   bool
	}{
		{"validated ID inside a URL, lower score", url, linkFinding(20, 30, 0.5, "CA_SIN", "CASINRecognizer"), true},
		{"validated ID at the end of a URL", url, linkFinding(40, 50, 0.5, "DE_HEALTH_INSURANCE", "DEHealthInsuranceRecognizer"), true},
		{"validated ID at the start of a URL", url, linkFinding(10, 20, 0.5, "CA_SIN", "CASINRecognizer"), true},
		{"validated ID over the head of an e-mail", email, linkFinding(0, 11, 0.6, "CA_SIN", "CASINRecognizer"), true},
		{"validated ID over the tail of a URL", url, linkFinding(45, 60, 0.5, "UK_NHS", "UKNHSRecognizer"), true},
		{"wallet inside a URL", url, linkFinding(20, 40, 0.5, "CRYPTO", "CryptoRecognizer"), true},
		{"ID inside a URL, higher score", url, linkFinding(20, 30, 0.97, "ID", "DEClinicalIDRecognizer"), true},
		{"deny-list term inside a URL, higher score", linkFinding(10, 50, 0.6, "URL", "URLRecognizer"), linkFinding(18, 26, 1.0, "PROJECT_CODENAME", "DenyList"), true},
		// Score decides otherwise.
		{"ID inside a URL, lower score", url, linkFinding(20, 30, 0.85, "ID", "DEClinicalIDRecognizer"), false},
		{"licence pattern inside an e-mail", email, linkFinding(4, 14, 0.4, "IT_DRIVER_LICENSE", "ITDriverLicenseRecognizer"), false},
		{"date inside an e-mail", email, linkFinding(4, 14, 0.6, "DATE_TIME", "DateRecognizer"), false},
		{"deny-list term inside an e-mail", email, linkFinding(4, 14, 1.0, "PROJECT_CODENAME", "DenyList"), false},
		{"phone over the head of an e-mail", email, linkFinding(0, 11, 0.6, "PHONE_NUMBER", "PhoneRecognizer"), false},
		{"IBAN that fails its check inside a URL", url, linkFinding(20, 40, 0.5, "IBAN_CODE", "IBANRecognizer"), false},
		{"card number that fails Luhn inside a URL", url, linkFinding(20, 36, 0.3, "CREDIT_CARD", "CreditCardRecognizer"), false},
		{"wallet over the tail of a URL", url, linkFinding(40, 60, 0.5, "CRYPTO", "CryptoRecognizer"), false},
		{"NER finding inside a URL", url, linkFinding(20, 30, 0.5, "PERSON", "GLiNERRecognizer"), false},
		{"username inside an e-mail", email, linkFinding(4, 17, 0.85, "PERSON", "UsernameRecognizer"), false},
		{"UUID inside a URL", url, linkFinding(20, 30, 1.0, "UUID", "UUIDRecognizer"), false},
		{"validated ID covering the whole URL", url, linkFinding(0, 60, 0.5, "CA_SIN", "CASINRecognizer"), false},
		{"validated ID on the URL's exact span", url, linkFinding(10, 50, 0.5, "CA_SIN", "CASINRecognizer"), false},
		{"e-mail inside a URL", url, linkFinding(20, 40, 0.5, "EMAIL_ADDRESS", "EmailRecognizer"), false},
	}
	for _, tc := range cases {
		if got := shouldReplace(tc.link, tc.other); got != tc.otherWins {
			t.Errorf("%s: shouldReplace(link, other) = %v, want %v", tc.name, got, tc.otherWins)
		}
		if tc.otherWins && shouldReplace(tc.other, tc.link) {
			t.Errorf("%s: the link displaced the other finding", tc.name)
		}
	}
	// A wallet inside a SECRET still wins it.
	secret := linkFinding(0, 60, 1.0, "SECRET", "SecretRecognizer")
	wallet := linkFinding(10, 40, 0.5, "CRYPTO", "CryptoRecognizer")
	if !shouldReplace(secret, wallet) || shouldReplace(wallet, secret) {
		t.Error("CRYPTO inside SECRET should win at any score")
	}
}

// TestRemoveConflicts_IDInsideLink: a validated ID keeps its span and the link
// the rest at any score; any other ID only when it outscores the link.
func TestRemoveConflicts_IDInsideLink(t *testing.T) {
	url := linkFinding(10, 50, 0.95, "URL", "URLRecognizer")
	sin := linkFinding(20, 30, 0.5, "CA_SIN", "CASINRecognizer")
	got := RemoveConflicts([]RecognizerResult{url, sin})
	want := []RecognizerResult{
		linkFinding(10, 20, 0.95, "URL", "URLRecognizer"),
		sin,
		linkFinding(30, 50, 0.95, "URL", "URLRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("validated: got %+v, want %+v", got, want)
	}

	id := linkFinding(20, 30, 0.85, "ID", "DEClinicalIDRecognizer")
	if got := RemoveConflicts([]RecognizerResult{url, id}); !reflect.DeepEqual(got, []RecognizerResult{url}) {
		t.Errorf("lower-scoring ID: got %+v, want the URL alone", got)
	}
	id.Score = 0.97
	got = RemoveConflicts([]RecognizerResult{url, id})
	want = []RecognizerResult{linkFinding(10, 20, 0.95, "URL", "URLRecognizer"), id, linkFinding(30, 50, 0.95, "URL", "URLRecognizer")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("higher-scoring ID: got %+v, want %+v", got, want)
	}
}

// TestRemoveConflicts_WeakMatchDoesNotSplitEmail: a low-precision match in an
// e-mail address loses to it, so an operator that keeps the match's type
// cannot show part of the address.
func TestRemoveConflicts_WeakMatchDoesNotSplitEmail(t *testing.T) {
	const text = "mail tabonkoung@tutanota.com now"
	email := linkFinding(5, 28, 1.0, "EMAIL_ADDRESS", "EmailRecognizer")
	for _, inner := range []RecognizerResult{
		linkFinding(5, 15, 0.4, "IT_DRIVER_LICENSE", "ITDriverLicenseRecognizer"),
		linkFinding(5, 15, 0.6, "DATE_TIME", "DateRecognizer"),
		linkFinding(16, 24, 1.0, "PROJECT_CODENAME", "DenyList"),
		linkFinding(5, 15, 0.85, "PERSON", "UsernameRecognizer"),
	} {
		got := linkSpans(text, RemoveConflictsInText(text, []RecognizerResult{email, inner}))
		if want := []string{"EMAIL_ADDRESS:tabonkoung@tutanota.com"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s %q: got %q, want %q", inner.EntityType, text[inner.Start:inner.End], got, want)
		}
	}
}

// TestRemoveConflicts_LinkNeverTakesALosingIDsBytes: a validated ID in a URL
// that loses to a third finding keeps the bytes that finding leaves; the URL
// gets none.
func TestRemoveConflicts_LinkNeverTakesALosingIDsBytes(t *testing.T) {
	url := linkFinding(0, 50, 0.95, "URL", "URLRecognizer")
	id := linkFinding(10, 20, 0.85, "CA_SIN", "CASINRecognizer")
	iban := linkFinding(15, 30, 1.0, "IBAN_CODE", "IBANRecognizer")
	got := RemoveConflicts([]RecognizerResult{url, id, iban})
	want := []RecognizerResult{
		linkFinding(0, 10, 0.95, "URL", "URLRecognizer"),
		linkFinding(10, 15, 0.85, "CA_SIN", "CASINRecognizer"),
		iban,
		linkFinding(30, 50, 0.95, "URL", "URLRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	// An NER finding or a non-validated ID is ranked by score: the URL keeps
	// the stretch.
	for _, other := range []RecognizerResult{
		linkFinding(5, 20, 0.5, "PERSON", "GLiNERRecognizer"),
		linkFinding(5, 20, 0.85, "ID", "DEClinicalIDRecognizer"),
	} {
		got = RemoveConflicts([]RecognizerResult{url, other, iban})
		for _, g := range got {
			if g.EntityType == other.EntityType {
				t.Errorf("%s took a stretch of the URL: %+v", other.EntityType, got)
			}
		}
	}
}

// TestLeftoverPieces_TierZeroInsideBeatenLink: a stretch has tier 0 exactly
// where its loser beats a link loser over it, and the stretches of a loser
// cover it once.
func TestLeftoverPieces_TierZeroInsideBeatenLink(t *testing.T) {
	rng := rand.New(rand.NewSource(20261228))
	types := []struct{ entity, recognizer string }{
		{"URL", "URLRecognizer"}, {"EMAIL_ADDRESS", "EmailRecognizer"}, {"CA_SIN", "CASINRecognizer"},
		{"UK_NHS", "UKNHSRecognizer"}, {"ID", "DEClinicalIDRecognizer"}, {"PERSON", "GLiNERRecognizer"},
		{"UUID", "UUIDRecognizer"}, {"CRYPTO", "CryptoRecognizer"},
	}
	for iter := 0; iter < 5000; iter++ {
		n := 1 + rng.Intn(8)
		losers := make([]RecognizerResult, n)
		for i := range losers {
			s := rng.Intn(30)
			tp := types[rng.Intn(len(types))]
			losers[i] = linkFinding(s, s+rng.Intn(12), 0.5, tp.entity, tp.recognizer)
		}
		pieces := leftoverPieces(losers)
		next := map[int]int{} // loser id -> end of its last stretch
		for _, p := range pieces {
			l := losers[p.id]
			if p.RecognizerResult != l || p.start >= p.end {
				t.Fatalf("stretch %+v of loser %+v", p, l)
			}
			if e, ok := next[p.id]; (ok && e != p.start) || (!ok && p.start != l.Start) {
				t.Fatalf("stretches of %+v not contiguous at %d", l, p.start)
			}
			next[p.id] = p.end
			for x := p.start; x < p.end; x++ {
				inBeaten := false
				for _, o := range losers {
					if o.Start < o.End && beatsLink(l, o) && o.Start <= x && x < o.End {
						inBeaten = true
					}
				}
				want := 1
				switch {
				case inBeaten:
					want = 0
				case neverEvicts(l):
					want = 2
				}
				if p.tier != want {
					t.Fatalf("%+v at %d: tier %d, want %d; losers %+v", l, x, p.tier, want, losers)
				}
			}
		}
		for id, l := range losers {
			if l.Start < l.End && next[id] != l.End {
				t.Fatalf("stretches of %+v end at %d", l, next[id])
			}
		}
	}
}

// A link that lost only to a validated ID keeps the rest of its span from a
// weaker finding: the e-mail, not the model's PERSON, keeps "@tutanota.com".
func TestRemoveConflicts_LinkKeepsRestFromWeakerFinding(t *testing.T) {
	const text = "mail 712345677@tutanota.com now"
	for _, person := range []RecognizerResult{
		linkFinding(15, 23, 0.6, "PERSON", "GLiNERRecognizer"),
		linkFinding(15, 23, 0.85, "PERSON", "UsernameRecognizer"),
		linkFinding(5, 23, 0.9, "PERSON", "GLiNERRecognizer"),
	} {
		got := linkSpans(text, RemoveConflictsInText(text, []RecognizerResult{
			linkFinding(5, 27, 1, "EMAIL_ADDRESS", "EmailRecognizer"),
			linkFinding(5, 14, 0.5, "CA_SIN", "CASINRecognizer"),
			person,
		}))
		want := []string{"CA_SIN:712345677", "EMAIL_ADDRESS:@tutanota.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("PERSON %q %.2f: got %q, want %q", text[person.Start:person.End], person.Score, got, want)
		}
	}
	// A finding the link would not beat is resolved as before.
	got := linkSpans(text, RemoveConflictsInText(text, []RecognizerResult{
		linkFinding(5, 27, 0.6, "URL", "URLRecognizer"),
		linkFinding(5, 14, 0.4, "CA_SIN", "CASINRecognizer"),
		linkFinding(15, 23, 0.85, "PERSON", "UsernameRecognizer"),
	}))
	if want := []string{"CA_SIN:712345677", "PERSON:tutanota", "URL:.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stronger finding in the rest: got %q, want %q", got, want)
	}
}

// A link that an inner finding beats by main's rules (higher score, or a
// wallet in a URL) holds nothing back: a later finding over its end competes
// with the inner finding only, so "Anna Schulz" stays one PERSON.
func TestRemoveConflicts_LinkBeatenOnScoreHoldsNothingBack(t *testing.T) {
	const text = `{"url":"https://portal.example/p/Q482073154","name":"Anna Schulz"}`
	at := func(sub string, score float64, entity, recognizer string) RecognizerResult {
		for i := 0; i+len(sub) <= len(text); i++ {
			if text[i:i+len(sub)] == sub {
				return linkFinding(i, i+len(sub), score, entity, recognizer)
			}
		}
		t.Fatalf("%q not in text", sub)
		return RecognizerResult{}
	}
	url := at(`https://portal.example/p/Q482073154","name":"Anna`, 0.6, "URL", "URLRecognizer")
	person := at("Anna Schulz", 0.5, "PERSON", "GLiNERRecognizer")
	for _, inner := range []RecognizerResult{
		at("Q482073154", 0.85, "DE_HEALTH_INSURANCE", "DEHealthInsuranceRecognizer"),
		at("Q482073154", 0.85, "ID", "DEClinicalIDRecognizer"),
		at("Q482073154", 0.5, "CRYPTO", "CryptoRecognizer"),
	} {
		got := linkSpans(text, RemoveConflictsInText(text, []RecognizerResult{url, inner, person}))
		want := []string{"URL:https://portal.example/p/", inner.EntityType + ":Q482073154", `URL:","name":"`, "PERSON:Anna Schulz"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %.2f: got %q, want %q", inner.EntityType, inner.Score, got, want)
		}
	}
	// A validated ID that wins only through the link rule leaves the URL its
	// rest, as the URL kept whole would.
	url.Score = 0.95
	got := linkSpans(text, RemoveConflictsInText(text, []RecognizerResult{url, at("Q482073154", 0.85, "DE_HEALTH_INSURANCE", "DEHealthInsuranceRecognizer"), person}))
	want := []string{"URL:https://portal.example/p/", "DE_HEALTH_INSURANCE:Q482073154", `URL:","name":"Anna`, "PERSON: Schulz"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("URL 0.95: got %q, want %q", got, want)
	}
}

// A validated ID partly inside a link ranks first only inside it: outside, a
// stronger loser keeps the bytes, as without the link rule.
func TestRemoveConflicts_TierZeroOnlyInsideLink(t *testing.T) {
	x := linkFinding(0, 8, 0.9, "ID", "DEClinicalIDRecognizer")
	head := linkFinding(0, 2, 1.0, "IBAN_CODE", "IBANRecognizer")
	kept := linkFinding(10, 14, 1.0, "IBAN_CODE", "IBANRecognizer")
	url := linkFinding(8, 30, 0.6, "URL", "URLRecognizer")

	sin := linkFinding(4, 15, 0.5, "CA_SIN", "CASINRecognizer")
	got := RemoveConflicts([]RecognizerResult{x, head, kept, url, sin})
	want := []RecognizerResult{
		head,
		linkFinding(2, 8, 0.9, "ID", "DEClinicalIDRecognizer"),
		linkFinding(8, 10, 0.5, "CA_SIN", "CASINRecognizer"),
		kept,
		linkFinding(14, 15, 0.5, "CA_SIN", "CASINRecognizer"),
		linkFinding(15, 30, 0.6, "URL", "URLRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("validated:\n got %+v\nwant %+v", got, want)
	}

	// The review's repro: a phone number ending inside an e-mail address,
	// both losing to a kept finding, leaves its head to the 0.9 loser.
	email := linkFinding(8, 30, 1.0, "EMAIL_ADDRESS", "EmailRecognizer")
	phone := linkFinding(4, 15, 0.5, "PHONE_NUMBER", "PhoneRecognizer")
	secret := linkFinding(6, 20, 1.0, "SECRET", "SecretRecognizer")
	got = RemoveConflicts([]RecognizerResult{x, phone, email, head, secret})
	want = []RecognizerResult{
		head,
		linkFinding(2, 6, 0.9, "ID", "DEClinicalIDRecognizer"),
		secret,
		linkFinding(20, 30, 1.0, "EMAIL_ADDRESS", "EmailRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("phone:\n got %+v\nwant %+v", got, want)
	}
}
