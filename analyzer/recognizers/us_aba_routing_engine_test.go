package recognizers_test

import "testing"

// Engine-level overlaps for ABA_ROUTING_NUMBER. Helpers are in
// uk_engine_test.go.
func TestUKUSEngine_ABA(t *testing.T) {
	// The checksum-valid routing number (1.0) beats USBankRecognizer's
	// 8-17 digit account match (0.65 with "routing"/"account" nearby) and
	// USDriverLicenseRecognizer's bare nine digits; the account number next
	// to it stays a bank number.
	text := "Routing number: 019174008, account 12345678"
	ukusExpectWinner(t, text, "en", "019174008", "ABA_ROUTING_NUMBER")
	ukusExpectWinner(t, text, "en", "12345678", "US_BANK_NUMBER")

	// USDriverLicenseRecognizer boosted by "driver license" reaches 0.95,
	// still below the checksum.
	ukusExpectWinner(t, "driver license routing number 019174008", "en", "019174008", "ABA_ROUTING_NUMBER")

	ukusExpectWinner(t, "wire to ABA 0191-7400-8 today", "en", "0191-7400-8", "ABA_ROUTING_NUMBER")
	ukusExpectWinner(t, "Routingnummer 019174008, Konto 1234567890", "de", "019174008", "ABA_ROUTING_NUMBER")

	// Inside a URL it is reported on its own span and wins over the URL; an
	// ABA-only request (no URL recognizer) gets the same.
	url := "ABA lookup https://pay.example/p?id=019174008 today"
	ukusExpectWinner(t, url, "en", "019174008", "ABA_ROUTING_NUMBER")
	ukusExpectWinner(t, url, "en", "https://pay.example/p?id=", "URL")
	only := ukusEngine(t, url, "en", "ABA_ROUTING_NUMBER")
	if len(only) != 1 || url[only[0].Start:only[0].End] != "019174008" || only[0].Score != 1.0 {
		t.Errorf("entities=[ABA_ROUTING_NUMBER] on %q: got %s", url, ukusDescribe(url, only))
	}

	// A wrong check digit is not a routing number; the bank recognizer still covers it.
	ukusExpectNone(t, "Routing number: 019174009", "en", "ABA_ROUTING_NUMBER")
	ukusExpectCovered(t, "Routing number: 019174009", "en", "019174009")
}
