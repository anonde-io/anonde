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

	// Inside a URL the routing number scores 0.55, below the URL's 0.6, so
	// the URL finding covers the whole URL; a request for ABA numbers only
	// (no URL recognizer) still gets it.
	// (Keep bank words out of this URL: USBankRecognizer boosted to 0.65
	// replaces a 0.6 URL on its own, without the ABA recognizer.)
	url := "ABA lookup https://pay.example/p?id=019174008 today"
	ukusExpectWinner(t, url, "en", "https://pay.example/p?id=019174008", "URL")
	only := ukusEngine(t, url, "en", "ABA_ROUTING_NUMBER")
	if len(only) != 1 || url[only[0].Start:only[0].End] != "019174008" || only[0].Score != 0.55 {
		t.Errorf("entities=[ABA_ROUTING_NUMBER] on %q: got %s", url, ukusDescribe(url, only))
	}

	// A wrong check digit is not a routing number; the bank recognizer
	// still covers it, as without the ABA recognizer.
	ukusExpectNone(t, "Routing number: 019174009", "en", "ABA_ROUTING_NUMBER")
	ukusExpectCovered(t, "Routing number: 019174009", "en", "019174009")
}
