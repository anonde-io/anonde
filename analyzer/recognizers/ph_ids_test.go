package recognizers

import "testing"

// Synthetic Philippine identifiers (helpers in za_ids_test.go).

func TestIntlbPHPassportRecognizer(t *testing.T) {
	r := NewPHPassportRecognizer()
	f := intlbWant(t, r, "Philippine passport P4829031B", "PH_PASSPORT", "P4829031B")
	intlbScore(t, f, 0.45)
	intlbWant(t, r, "passport no. EC4829031", "PH_PASSPORT", "EC4829031")
	intlbWant(t, r, "pasaporte: P0000001A", "PH_PASSPORT", "P0000001A")
	intlbNone(t, r, "ref P4829031B")       // no context
	intlbNone(t, r, "passport P48290314")  // letter + 8 digits
	intlbNone(t, r, "passport EC482903")   // six digits (pre-2005, expired)
	intlbNone(t, r, "passport ECA4829031") // three letters
	intlbNone(t, r, "passport p4829031b")  // lower case
}

func TestIntlbPHTINRecognizer(t *testing.T) {
	r := NewPHTINRecognizer()
	f := intlbWant(t, r, "TIN 123-456-789-000", "PH_TIN", "123-456-789-000")
	intlbScore(t, f, 0.45)
	intlbWant(t, r, "TIN: 123-456-789", "PH_TIN", "123-456-789")
	intlbWant(t, r, "BIR TIN 123 456 789 00000", "PH_TIN", "123 456 789 00000")
	// A grouped four-digit branch: the run is one finding.
	intlbWant(t, r, "TIN: 123-456-789-0001 issued", "PH_TIN", "123-456-789-0001")
	intlbWant(t, r, "TIN hotline 917 123 456 7890", "PH_TIN", "917 123 456 7890")
	intlbWant(t, r, "taxpayer identification number 123456789000", "PH_TIN", "123456789000")
	intlbWant(t, r, "Tax ID 012345678", "PH_TIN", "012345678")
	intlbNone(t, r, "ref 123-456-789-000") // no context
	intlbNone(t, r, "TIN 123-456-7890")    // phone grouping
	intlbNone(t, r, "TIN 1234567890")      // ten digits
	intlbNone(t, r, "TIN 123-45-6789")     // US SSN shape
	intlbWant(t, r, "BIR-registered, 123-456-789-000", "PH_TIN", "123-456-789-000")
	// Turkish "bir" (one) is not a gate word.
	intlbNone(t, r, "Bir musteri 123456789012 numarasi ile geldi")
	// Tail of a phone number with a country code; head of a longer number.
	intlbNone(t, r, "TIN: call +234 803 123 4567")
	intlbNone(t, r, "TIN 123-456-789-000000")
	// Inside a URL or an e-mail address: over the whole of it.
	intlbWant(t, r, "TIN profile https://social.example.com/users/123456789", "PH_TIN", "https://social.example.com/users/123456789")
	intlbWant(t, r, "TIN 123456789@example.com", "PH_TIN", "123456789@example.com")
}

func TestIntlbPHUMIDRecognizer(t *testing.T) {
	r := NewPHUMIDRecognizer()
	f := intlbWant(t, r, "UMID CRN 0028-4829031-5", "PH_UMID", "0028-4829031-5")
	intlbScore(t, f, 0.5)
	intlbWant(t, r, "common reference number 002848290315", "PH_UMID", "002848290315")
	intlbWant(t, r, "SSS UMID 0028 4829031 5", "PH_UMID", "0028 4829031 5")
	intlbNone(t, r, "ref 0028-4829031-5")   // no context
	intlbNone(t, r, "UMID 0028-482903-5")   // six-digit middle block
	intlbNone(t, r, "UMID 00284829031")     // eleven digits
	intlbNone(t, r, "SSS no. 34-0123456-7") // SSS number, not the CRN
}
