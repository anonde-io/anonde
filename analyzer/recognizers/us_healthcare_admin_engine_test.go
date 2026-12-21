package recognizers_test

import "testing"

// Engine-level overlaps for the US health-insurance and healthcare-admin
// recognizers. Helpers are in uk_engine_test.go.
func TestUKUSEngine_HealthcareAdmin(t *testing.T) {
	// Labelled member ID (0.9) beats DEClinicalIDRecognizer's "ID" label
	// (0.85) and USPassportRecognizer (letter + 8 digits, 0.5).
	ukusExpectWinner(t, "Member ID: XYZ123456789", "en", "XYZ123456789", "US_HEALTH_INSURANCE_MEMBER_ID")
	ukusExpectWinner(t, "Member ID: H12345678", "en", "H12345678", "US_HEALTH_INSURANCE_MEMBER_ID")

	// Labelled claim number (0.9) beats USDriverLicenseRecognizer's bare
	// nine digits (0.6) and DEClinicalIDRecognizer's "ID" label (0.85).
	ukusExpectWinner(t, "Claim #: 673293803", "en", "673293803", "US_CLAIM_NUMBER")
	ukusExpectWinner(t, "Claim ID 12345678", "en", "12345678", "US_CLAIM_NUMBER")

	// A checksum-validated ID (UK NHS, 1.0) keeps its own type.
	ukusExpectWinner(t, "Claim number 1883194431", "en", "1883194431", "UK_NHS")

	// The prefixed prior-auth number (0.6) beats MedicalLicenseRecognizer's
	// two letters + digits (0.5, no licence keyword nearby).
	ukusExpectWinner(t, "Authorization approved: PA-1234567", "en", "PA-1234567", "US_PRIOR_AUTHORIZATION_NUMBER")
	ukusExpectWinner(t, "Prior authorization number: 123456789", "en", "123456789", "US_PRIOR_AUTHORIZATION_NUMBER")
	ukusExpectWinner(t, "Rx #: 1234567 filled at the pharmacy", "en", "1234567", "US_PRESCRIPTION_NUMBER")
	ukusExpectWinner(t, "Referral number: REF-1234567", "en", "REF-1234567", "US_REFERRAL_NUMBER")
	ukusExpectWinner(t, "Billing provider tax ID: 12-3456789", "en", "12-3456789", "US_PROVIDER_TAX_ID")

	// Overlaps another lane's recognizer may win: only coverage is pinned.
	ukusExpectCovered(t, "Federal tax ID 98-7654321", "en", "98-7654321")
	ukusExpectCovered(t, "Claim number 212-555-0143", "en", "212-555-0143")
	ukusExpectCovered(t, "Claim number: 4111111111111111", "en", "4111111111111111")
}
