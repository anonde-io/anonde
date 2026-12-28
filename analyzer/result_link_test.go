package analyzer

import (
	"math/rand"
	"reflect"
	"testing"
)

// Tests for the link rule of RemoveConflicts: a pattern finding over part of a
// URL or EMAIL_ADDRESS finding wins it, and the rest of the link stays a link.

func linkFinding(start, end int, score float64, entity, recognizer string) RecognizerResult {
	return RecognizerResult{Start: start, End: end, Score: score, EntityType: entity, RecognizerName: recognizer}
}

func TestShouldReplace_PatternOverLinkWins(t *testing.T) {
	url := linkFinding(10, 50, 0.95, "URL", "URLRecognizer")
	email := linkFinding(4, 30, 1.0, "EMAIL_ADDRESS", "EmailRecognizer")
	cases := []struct {
		name        string
		link, other RecognizerResult
		otherWins   bool
	}{
		{"ID inside a URL, lower score", url, linkFinding(20, 30, 0.5, "ID", "DEClinicalIDRecognizer"), true},
		{"ID at the end of a URL", url, linkFinding(40, 50, 0.5, "CA_SIN", "CASINRecognizer"), true},
		{"ID at the start of a URL", url, linkFinding(10, 20, 0.5, "CA_SIN", "CASINRecognizer"), true},
		{"phone over the head of an e-mail", email, linkFinding(0, 11, 0.6, "PHONE_NUMBER", "PhoneRecognizer"), true},
		{"licence over the tail of a URL", url, linkFinding(45, 60, 0.5, "UK_DRIVING_LICENCE", "UKDrivingLicenceRecognizer"), true},
		{"wallet inside a URL", url, linkFinding(20, 40, 0.5, "CRYPTO", "CryptoRecognizer"), true},
		{"deny-list term inside a URL", url, linkFinding(18, 26, 0.5, "DENY_LIST", "DenyList"), true},
		// Score decides otherwise.
		{"NER finding inside a URL", url, linkFinding(20, 30, 0.5, "PERSON", "GLiNERRecognizer"), false},
		{"username inside an e-mail", email, linkFinding(4, 17, 0.85, "PERSON", "UsernameRecognizer"), false},
		{"organization pattern inside a URL", url, linkFinding(20, 30, 0.5, "ORGANIZATION", "WellKnownOrgRecognizer"), false},
		{"UUID inside a URL", url, linkFinding(20, 30, 1.0, "UUID", "UUIDRecognizer"), false},
		{"pattern covering the whole URL", url, linkFinding(0, 60, 0.5, "SECRET", "SecretRecognizer"), false},
		{"pattern on the URL's exact span", url, linkFinding(10, 50, 0.5, "ID", "DEClinicalIDRecognizer"), false},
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

// TestRemoveConflicts_IDInsideLink: the ID keeps its span, the link the rest.
func TestRemoveConflicts_IDInsideLink(t *testing.T) {
	url := linkFinding(10, 50, 0.95, "URL", "URLRecognizer")
	id := linkFinding(20, 30, 0.5, "ID", "DEClinicalIDRecognizer")
	got := RemoveConflicts([]RecognizerResult{url, id})
	want := []RecognizerResult{
		linkFinding(10, 20, 0.95, "URL", "URLRecognizer"),
		id,
		linkFinding(30, 50, 0.95, "URL", "URLRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestRemoveConflicts_LinkNeverTakesALosingIDsBytes: an ID in a URL that loses
// to a third finding keeps the bytes that finding leaves; the URL gets none.
func TestRemoveConflicts_LinkNeverTakesALosingIDsBytes(t *testing.T) {
	url := linkFinding(0, 50, 0.95, "URL", "URLRecognizer")
	id := linkFinding(10, 20, 0.85, "ID", "DEClinicalIDRecognizer")
	iban := linkFinding(15, 30, 1.0, "IBAN_CODE", "IBANRecognizer")
	got := RemoveConflicts([]RecognizerResult{url, id, iban})
	want := []RecognizerResult{
		linkFinding(0, 10, 0.95, "URL", "URLRecognizer"),
		linkFinding(10, 15, 0.85, "ID", "DEClinicalIDRecognizer"),
		iban,
		linkFinding(30, 50, 0.95, "URL", "URLRecognizer"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	// An NER finding is ranked by score: the URL keeps the stretch.
	person := linkFinding(5, 20, 0.5, "PERSON", "GLiNERRecognizer")
	got = RemoveConflicts([]RecognizerResult{url, person, iban, linkFinding(12, 17, 1.0, "ID", "X")})
	for _, g := range got {
		if g.EntityType == "PERSON" {
			t.Errorf("NER finding took a stretch of the URL: %+v", got)
		}
	}
}

// TestLeftoverTiers_MatchBeatsLink: tier 0 is exactly "beats a link loser".
func TestLeftoverTiers_MatchBeatsLink(t *testing.T) {
	rng := rand.New(rand.NewSource(20261228))
	types := []struct{ entity, recognizer string }{
		{"URL", "URLRecognizer"}, {"EMAIL_ADDRESS", "EmailRecognizer"}, {"ID", "R"},
		{"PERSON", "GLiNERRecognizer"}, {"UUID", "UUIDRecognizer"}, {"PHONE_NUMBER", "P"},
		{"PERSON", "UsernameRecognizer"},
	}
	for iter := 0; iter < 3000; iter++ {
		n := 1 + rng.Intn(8)
		losers := make([]RecognizerResult, n)
		for i := range losers {
			s := rng.Intn(30)
			tp := types[rng.Intn(len(types))]
			losers[i] = linkFinding(s, s+rng.Intn(12), 0.5, tp.entity, tp.recognizer)
		}
		for _, l := range leftoverTiers(losers) {
			beats := false
			for _, o := range losers {
				if o.Start < o.End && beatsLink(l.RecognizerResult, o) {
					beats = true
				}
			}
			if (l.tier == 0) != beats {
				t.Fatalf("%+v: tier %d, beats a link loser %v; losers %+v", l.RecognizerResult, l.tier, beats, losers)
			}
			if neverEvicts(l.RecognizerResult) != (l.tier == 2) {
				t.Fatalf("%+v: tier %d", l.RecognizerResult, l.tier)
			}
		}
	}
}

// A link that lost to a finding inside it keeps the rest of its span from a
// weaker finding: the e-mail, not the model's PERSON, keeps "@tutanota.com".
func TestRemoveConflicts_LinkKeepsRestFromWeakerFinding(t *testing.T) {
	const text = "mail tabonkoung@tutanota.com now"
	at := func(s, e int, score float64, entity, recognizer string) RecognizerResult {
		return RecognizerResult{Start: s, End: e, Score: score, EntityType: entity, RecognizerName: recognizer}
	}
	for _, person := range []RecognizerResult{
		at(16, 24, 0.6, "PERSON", "GLiNERRecognizer"),
		at(16, 24, 0.85, "PERSON", "UsernameRecognizer"),
		at(5, 24, 0.9, "PERSON", "GLiNERRecognizer"),
	} {
		got := RemoveConflictsInText(text, []RecognizerResult{
			at(5, 28, 1, "EMAIL_ADDRESS", "EmailRecognizer"),
			at(5, 15, 0.4, "IT_DRIVER_LICENSE", "ITDriverLicenseRecognizer"),
			person,
		})
		var spans []string
		for _, r := range got {
			spans = append(spans, r.EntityType+":"+text[r.Start:r.End])
		}
		want := []string{"IT_DRIVER_LICENSE:tabonkoung", "EMAIL_ADDRESS:@tutanota.com"}
		if !reflect.DeepEqual(spans, want) {
			t.Errorf("PERSON %q %.2f: got %q, want %q", text[person.Start:person.End], person.Score, spans, want)
		}
	}
	// A finding the link would not beat is resolved as before.
	got := RemoveConflictsInText(text, []RecognizerResult{
		at(5, 28, 0.6, "URL", "URLRecognizer"),
		at(5, 15, 0.4, "IT_DRIVER_LICENSE", "ITDriverLicenseRecognizer"),
		at(16, 24, 0.85, "PERSON", "UsernameRecognizer"),
	})
	var spans []string
	for _, r := range got {
		spans = append(spans, r.EntityType+":"+text[r.Start:r.End])
	}
	if want := []string{"IT_DRIVER_LICENSE:tabonkoung", "PERSON:tutanota", "URL:.com"}; !reflect.DeepEqual(spans, want) {
		t.Errorf("stronger finding in the rest: got %q, want %q", spans, want)
	}
}
