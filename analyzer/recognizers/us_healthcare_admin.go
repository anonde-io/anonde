package recognizers

import "regexp"

// US healthcare administrative identifiers. None has a national syntax: each
// is assigned by a payer, a pharmacy or the IRS, so these recognizers are
// heuristics anchored on the label that names the number.
//
//   - Prior authorization and referral numbers: CMS-1500 claim form item 23
//     ("Prior Authorization Number"), which carries the payer-assigned prior
//     authorization or referral number. CMS MLN web-based training "1500"
//     lesson 4, "Insurance & Authorization" (cms.gov).
//   - Claim numbers: the reference number on an explanation of benefits.
//     CMS, "Explanation of benefits" (cms.gov/medical-bill-rights).
//   - Prescription numbers: pharmacy-assigned reference numbers. CMS Medicare
//     Part D 340B repository companion guide (cms.gov).
//   - Provider tax IDs: CMS-1500 item 25 (federal tax ID, EIN or SSN). The
//     EIN format is IRS Publication 1635: "a nine-digit number ... in the
//     following format: XX-XXXXXXX". Valid two-digit prefixes are IRS, "How
//     EINs are assigned and valid EIN prefixes" (irs.gov).
//
// Label and value shapes follow Presidio's us_healthcare_admin_recognizers.
// Go's RE2 has no lookbehind, so the label is matched and the value is
// reported through capture group 1.
//
// Two tiers per recognizer:
//   - labelled, score 0.9: the label directly precedes the value. That beats
//     the generic patterns that also match a run of digits next to a label
//     (DEClinicalIDRecognizer's "ID"-anchored 0.85, USDriverLicenseRecognizer
//     on nine digits at 0.6, MedicalLicenseRecognizer on "PA-1234567" at 0.5
//     or 0.85 boosted) and stays below the checksum recognizers (UK NHS,
//     US NPI, AU TFN at 1.0) when a number happens to pass one of them.
//   - prefixed, score 0.6: a value with its own prefix ("PA-", "CLM-", "RX",
//     "REF-"/"INF-", or a valid EIN) and a cue word nearby. 0.6 beats
//     MedicalLicenseRecognizer's unboosted 0.5 on "PA-1234567".
//
// English only, like the other US healthcare recognizers.

// ukusAdminSep is the separator Presidio accepts between label and value:
// "#", "no.", "number" or "id" (optionally followed by a colon), a bare colon,
// or whitespace. Extended for key-value data: '_' or nothing before the
// suffix ("claim_number", "claimId"), '=' as well as ':', and quotes around
// the key end and the value ("\"rx_number\": \"1234567\"").
const ukusAdminSep = `(?:[\s_]*(?:#|no\.?|number|id)["']?\s*[:=]?\s*["']?|["']?\s*[:=]\s*["']?|\s+)`

// ukusW separates the words of a multi-word label: blanks, '_' or nothing
// ("prior authorization", "prior_authorization", "priorAuthorization").
const ukusW = `[\s_]*`

var (
	ukusPriorAuthLabelledRE = regexp.MustCompile(
		`(?i:\b(?:prior` + ukusW + `authori[sz]ation|prior` + ukusW + `auth|pre-?authori[sz]ation|pre-?auth|authori[sz]ation)` +
			ukusAdminSep + `)((?i:PA-?)?\d{6,12})\b`,
	)
	ukusPriorAuthPrefixedRE = regexp.MustCompile(`\b(?i:PA)-?\d{6,12}\b`)

	ukusClaimLabelledRE = regexp.MustCompile(
		`(?i:\bclaim` + ukusAdminSep + `)((?i:CLM-?)?\d{6,15})\b`,
	)
	ukusClaimPrefixedRE = regexp.MustCompile(`\b(?i:CLM)-?\d{6,15}\b`)

	ukusRxLabelledRE = regexp.MustCompile(
		`(?i:\b(?:rx|prescription)` + ukusAdminSep + `)((?i:RX-?)?\d{6,12})\b`,
	)
	ukusRxPrefixedRE = regexp.MustCompile(`\b(?i:RX)-?\d{6,12}\b`)

	ukusReferralLabelledRE = regexp.MustCompile(
		`(?i:\breferral` + ukusAdminSep + `)((?:(?i:REF|INF)-?)?\d{6,12})\b`,
	)
	ukusReferralPrefixedRE = regexp.MustCompile(`\b(?i:REF|INF)-?\d{6,12}\b`)

	// Provider tax ID labels, from Presidio: "billing provider tax ID",
	// "rendering provider TIN", "provider EIN", "billing provider", ...
	ukusProviderTaxIDLabelledRE = regexp.MustCompile(
		`(?i:\b(?:(?:(?:billing|rendering|healthcare)` + ukusW + `provider|provider` + ukusW + `organi[sz]ation|provider)` +
			ukusW + `(?:tax` + ukusW + `(?:id|number|identification` + ukusW + `number)|tin|ein)|billing` + ukusW + `provider)` +
			ukusAdminSep + `)(\d{2}-\d{7})\b`,
	)
	ukusEINRE = regexp.MustCompile(`\b\d{2}-\d{7}\b`)
)

var (
	ukusPriorAuthCues   = []string{"authorization", "authorisation", "auth", "preauthorization", "pre-authorization", "prior auth", "approval", "approved"}
	ukusClaimCues       = []string{"claim", "claims", "billing", "explanation of benefits", "eob"}
	ukusRxCues          = []string{"prescription", "prescriptions", "pharmacy", "medication", "refill", "dispensed"}
	ukusReferralCues    = []string{"referral", "referred", "referring", "infusion", "specialty"}
	ukusProviderTaxCues = []string{"tax", "tin", "ein", "fein", "employer identification", "billing", "provider"}
)

// ukusEINPrefixValid reports whether the first two digits are a prefix the
// IRS lists as assigned (irs.gov, "How EINs are assigned and valid EIN
// prefixes", read 2026-12-21). Unlisted: 00, 07-09, 17-19, 28-29, 49, 69-70,
// 78-79, 89, 96-97.
func ukusEINPrefixValid(s string) bool {
	if len(s) < 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return false
	}
	switch int(s[0]-'0')*10 + int(s[1]-'0') {
	case 0, 7, 8, 9, 17, 18, 19, 28, 29, 49, 69, 70, 78, 79, 89, 96, 97:
		return false
	}
	return true
}

// NewUSPriorAuthorizationRecognizer detects payer prior authorization numbers
// (US_PRIOR_AUTHORIZATION_NUMBER).
func NewUSPriorAuthorizationRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USPriorAuthorizationRecognizer",
		entity:    "US_PRIOR_AUTHORIZATION_NUMBER",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusPriorAuthLabelledRE, group: 1, score: 0.9},
			{re: ukusPriorAuthPrefixedRE, score: 0.6, cues: ukusPriorAuthCues},
		},
	}
}

// NewUSClaimNumberRecognizer detects healthcare claim numbers
// (US_CLAIM_NUMBER).
func NewUSClaimNumberRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USClaimNumberRecognizer",
		entity:    "US_CLAIM_NUMBER",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusClaimLabelledRE, group: 1, score: 0.9},
			{re: ukusClaimPrefixedRE, score: 0.6, cues: ukusClaimCues},
		},
	}
}

// NewUSPrescriptionNumberRecognizer detects pharmacy prescription numbers
// (US_PRESCRIPTION_NUMBER).
func NewUSPrescriptionNumberRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USPrescriptionNumberRecognizer",
		entity:    "US_PRESCRIPTION_NUMBER",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusRxLabelledRE, group: 1, score: 0.9},
			{re: ukusRxPrefixedRE, score: 0.6, cues: ukusRxCues},
		},
	}
}

// NewUSReferralNumberRecognizer detects healthcare referral numbers
// (US_REFERRAL_NUMBER).
func NewUSReferralNumberRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USReferralNumberRecognizer",
		entity:    "US_REFERRAL_NUMBER",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusReferralLabelledRE, group: 1, score: 0.9},
			{re: ukusReferralPrefixedRE, score: 0.6, cues: ukusReferralCues},
		},
	}
}

// NewUSProviderTaxIDRecognizer detects provider EINs (US_PROVIDER_TAX_ID).
// Only the EIN shape (XX-XXXXXXX), so an SSN (XXX-XX-XXXX) never matches;
// without a label, the prefix must also be one the IRS lists. Presidio ships this recognizer disabled;
// anonde keeps it on but hard-gated: a provider label, or a tax cue nearby.
func NewUSProviderTaxIDRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USProviderTaxIDRecognizer",
		entity:    "US_PROVIDER_TAX_ID",
		languages: []string{"en"},
		patterns: []ukusPattern{
			// After a provider-tax label the label carries the precision,
			// and the IRS adds prefixes over time, so no prefix check.
			{re: ukusProviderTaxIDLabelledRE, group: 1, score: 0.9},
			{re: ukusEINRE, score: 0.6, cues: ukusProviderTaxCues, valid: ukusEINPrefixValid},
		},
	}
}
