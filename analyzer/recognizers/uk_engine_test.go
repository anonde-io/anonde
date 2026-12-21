package recognizers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// Engine-level tests for the UK and US recognizers: they run the real default
// pattern engine (anonde.DefaultAnalyzerEngine, no NER) with conflict
// resolution on, so they prove both that the recognizers are registered and
// which finding survives an overlap. No test relies on an exact tie (same
// span, score and length), which the resolver settles nondeterministically.

// ukusEngine runs the default engine the way the server does (threshold 0.3,
// conflicts removed). entities, when given, restricts the request as the
// Presidio-compat API does.
func ukusEngine(t *testing.T, text, lang string, entities ...string) []analyzer.RecognizerResult {
	t.Helper()
	out, err := anonde.DefaultAnalyzerEngine().Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language:        lang,
		Entities:        entities,
		ScoreThreshold:  0.3,
		RemoveConflicts: true,
	})
	if err != nil {
		t.Fatalf("analyze %q: %v", text, err)
	}
	return out
}

// ukusExpectWinner asserts that a finding of entity covers exactly want, and
// that no other surviving finding overlaps it. That is both the conflict
// outcome and the leak check: the whole surface is redacted under one label.
func ukusExpectWinner(t *testing.T, text, lang, want, entity string) {
	t.Helper()
	out := ukusEngine(t, text, lang)
	s := strings.Index(text, want)
	if s < 0 {
		t.Fatalf("test bug: %q not in %q", want, text)
	}
	e := s + len(want)
	found := false
	for _, f := range out {
		if f.Start == s && f.End == e && f.EntityType == entity {
			found = true
			continue
		}
		if f.Start < e && f.End > s {
			t.Errorf("%q: other finding %s %q (%s, %.2f) overlaps %q", text, f.EntityType,
				text[f.Start:f.End], f.RecognizerName, f.Score, want)
		}
	}
	if !found {
		t.Fatalf("%q: no surviving %s covering %q; got %s", text, entity, want, ukusDescribe(text, out))
	}
}

// ukusExpectCovered asserts that one surviving finding covers all of want,
// whatever its type. For overlaps whose winner is another set's
// recognizer, only the leak outcome is pinned.
func ukusExpectCovered(t *testing.T, text, lang, want string) {
	t.Helper()
	out := ukusEngine(t, text, lang)
	s := strings.Index(text, want)
	if s < 0 {
		t.Fatalf("test bug: %q not in %q", want, text)
	}
	for _, f := range out {
		if f.Start <= s && f.End >= s+len(want) {
			return
		}
	}
	t.Errorf("%q: nothing covers %q; got %s", text, want, ukusDescribe(text, out))
}

// ukusExpectBytesCovered asserts that every byte of want is inside some
// surviving finding (the findings together redact it).
func ukusExpectBytesCovered(t *testing.T, text, lang, want string) {
	t.Helper()
	out := ukusEngine(t, text, lang)
	s := strings.Index(text, want)
	if s < 0 {
		t.Fatalf("test bug: %q not in %q", want, text)
	}
	for i := s; i < s+len(want); i++ {
		covered := false
		for _, f := range out {
			if f.Start <= i && i < f.End {
				covered = true
				break
			}
		}
		if !covered {
			t.Errorf("%q: byte %d (%q) of %q is not redacted; got %s", text, i, text[i], want, ukusDescribe(text, out))
			return
		}
	}
}

// ukusExpectNone asserts that none of the given entity types survives.
func ukusExpectNone(t *testing.T, text, lang string, entities ...string) {
	t.Helper()
	out := ukusEngine(t, text, lang)
	for _, f := range out {
		for _, e := range entities {
			if f.EntityType == e {
				t.Errorf("%q: unexpected %s %q (%s)", text, e, text[f.Start:f.End], f.RecognizerName)
			}
		}
	}
}

func ukusDescribe(text string, out []analyzer.RecognizerResult) string {
	var b strings.Builder
	for _, f := range out {
		b.WriteString(f.EntityType + "(" + text[f.Start:f.End] + "," + f.RecognizerName + ") ")
	}
	return b.String()
}

// ukusL6Entities are the entity types the UK and US recognizers introduce (POSTAL_CODE is
// shared, so negative tests check it separately).
var ukusL6Entities = []string{
	"UK_VEHICLE_REGISTRATION", "UK_PASSPORT", "UK_DRIVING_LICENCE", "ABA_ROUTING_NUMBER",
	"US_HEALTH_INSURANCE_MEMBER_ID", "US_PRIOR_AUTHORIZATION_NUMBER", "US_CLAIM_NUMBER",
	"US_PRESCRIPTION_NUMBER", "US_REFERRAL_NUMBER", "US_PROVIDER_TAX_ID",
}

func TestUKUSEngine_UK(t *testing.T) {
	// UK_PASSPORT (0.8) beats USDriverLicenseRecognizer's bare nine digits
	// (0.6, no licence keyword nearby).
	ukusExpectWinner(t, "Passport number: 673293803", "en", "673293803", "UK_PASSPORT")

	// USDriverLicenseRecognizer boosted by its own keyword (0.95) beats the
	// passport cue (0.8): the label nearest in meaning wins; either redacts.
	ukusExpectWinner(t, "driver license 673293803, passport", "en", "673293803", "US_DRIVER_LICENSE")

	// UK_NINO (validated, 1.0) beats the member-ID cue path (0.45) that the
	// word "insurance" triggers.
	ukusExpectWinner(t, "National Insurance number AB123456C", "en", "AB123456C", "UK_NINO")

	// UK_DRIVING_LICENCE (0.85) beats the member-ID cue path (0.45) on the
	// 16-character driver number.
	ukusExpectWinner(t, "Driving licence WALKE803214JD9AB, insurance policy attached", "en",
		"WALKE803214JD9AB", "UK_DRIVING_LICENCE")

	ukusExpectWinner(t, "Vehicle registration AB51 ABC", "en", "AB51 ABC", "UK_VEHICLE_REGISTRATION")

	// A UK address: the street and the postcode are separate findings, and
	// the whole postcode is covered.
	text := "Address: 12 Baker Street, London EC1A 1BB"
	ukusExpectWinner(t, text, "en", "EC1A 1BB", "POSTAL_CODE")
	ukusExpectWinner(t, text, "en", "12 Baker Street", "STREET_ADDRESS")

	// Runs for every language: German documents with German cues.
	ukusExpectWinner(t, "Anschrift: 4 Kings Road, Reading RG1 3AR", "de", "RG1 3AR", "POSTAL_CODE")
	ukusExpectWinner(t, "Britischer Führerschein WALKE803214JD9AB", "de", "WALKE803214JD9AB", "UK_DRIVING_LICENCE")
	ukusExpectWinner(t, "Kennzeichen WR19 BCD", "de", "WR19 BCD", "UK_VEHICLE_REGISTRATION")
	ukusExpectWinner(t, "britischer Reisepass 673293803", "de", "673293803", "UK_PASSPORT")

	// The tail of a phone number next to a passport field stays with the
	// phone finding, which must cover the country code too.
	ukusExpectWinner(t, "Passport: 512730468 - Telephone: +999 123456789", "en", "+999 123456789", "PHONE_NUMBER")

	// A UK or US value inside a URL, even a wrapped one, leaves the whole URL to
	// URLRecognizer.
	ukusExpectWinner(t, "Passport scan (www.example.com/p?id=123456789)", "en",
		"www.example.com/p?id=123456789", "URL")
	ukusExpectWinner(t, "Driving licence check <www.example.co.uk/dl?n=WALKE803214JD9AB>", "en",
		"www.example.co.uk/dl?n=WALKE803214JD9AB", "URL")
	ukusExpectWinner(t, "Postal code lookup (www.example.co.uk/pc?q=SW1A1AA)", "en",
		"www.example.co.uk/pc?q=SW1A1AA", "URL")
	// In compact JSON urlRE runs across '","' into the next value and stops
	// at its first blank; the licence finding covers the rest.
	ukusExpectBytesCovered(t, `{"photo":"https://example.com/p/1","driving_licence":"WALKE 803214 JD 9AB"}`, "en",
		"WALKE 803214 JD 9AB")
	// A URL elsewhere in compact JSON does not switch the others off.
	ukusExpectWinner(t, `{"reisepass":"512730468","profil":"https://example.com/u/1"}`, "de",
		"512730468", "UK_PASSPORT")
	ukusExpectWinner(t, `{"postcode":"SW1A 1AA","profile":"https://example.com/u/1"}`, "en",
		"SW1A 1AA", "POSTAL_CODE")

	// No cue, no finding.
	ukusExpectNone(t, "Ticket EC1A 1BB closed, batch AB51 ABC, order 673293803", "en", ukusL6Entities...)
	ukusExpectNone(t, "Ticket EC1A 1BB closed", "en", "POSTAL_CODE")
}

// TestUKUSEngine_Negatives runs everyday numbers that sit next to the cue
// words through the engine: none may surface as a UK or US type.
func TestUKUSEngine_Negatives(t *testing.T) {
	en := []string{
		"Call the claims line at 212-555-0143 or +44 20 7946 0958.",
		"Invoice INV-2024-001234, total $1,234.56, due 12/31/2024, order #48213377.",
		"IBAN GB82 WEST 1234 5698 7654 32, BIC DEUTDEFF500, card 4111 1111 1111 1111.",
		"Our insurance policy covers COVID19 testing under ISO9001 procedures.",
		"Release v2.14.3 shipped on 2024-03-01 with build 20240301.",
		"The vehicle, a BMW 320D, was serviced at 30,000 miles.",
		"Authorization: Bearer abc123456",
		"UUID 123e4567-e89b-12d3-a456-426614174000 in the routing table",
	}
	for _, text := range en {
		ukusExpectNone(t, text, "en", ukusL6Entities...)
	}
	de := []string{
		"Rechnung Nr. 2024-001234 vom 12.03.2024 über 1.234,56 EUR.",
		"Tel. 030 12345678, IBAN DE89 3704 0044 0532 0130 00, Hauptstr. 8, 10115 Berlin.",
		"Kennzeichen B-AB 1234, Führerschein Klasse B seit 2001.",
	}
	for _, text := range de {
		ukusExpectNone(t, text, "de", ukusL6Entities...)
	}
}
