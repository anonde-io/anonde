package recognizers

import "regexp"

// US healthcare administrative identifiers: no national syntax, so heuristics anchored on
// the label. Sources: CMS-1500 items 23 and 25, EOB reference number (cms.gov), IRS
// Publication 1635 for EIN. Label and value shapes follow Presidio; RE2 has no lookbehind,
// so the value is capture group 1.
//
// Tiers: labelled 0.9 (label directly precedes the value); prefixed 0.6 (own prefix plus a
// nearby cue).

// ukusAdminSep is the label-value separator Presidio accepts ("#", "no.", "number", "id",
// colon, whitespace), extended for key-value data: '_' or nothing, '=' as well as ':',
// and quotes.
const ukusAdminSep = `(?:` + ukusAdminNumSep + `|["']?\s*[:=]\s*["']?|\s+)`

// ukusAdminNumSep is the explicit number marker of ukusAdminSep ("#", "no.", "number", "id").
const ukusAdminNumSep = `[\s_]*(?:#|no\.?|number|id)["']?\s*[:=]?\s*["']?`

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

	// "rx" is also the receive counter of network logs ("rx=98765432", "RX 1234567
	// frames"): followed by '=' or a blank it needs a prescription cue nearby.
	ukusRxLabelledRE = regexp.MustCompile(
		`(?i:\b(?:prescription` + ukusAdminSep + `|rx(?:` + ukusAdminNumSep + `|["']?\s*:\s*["']?)))((?i:RX-?)?\d{6,12})\b`,
	)
	ukusRxBareLabelRE = regexp.MustCompile(
		`(?i:\brx(?:["']?\s*=\s*["']?|\s+))((?i:RX-?)?\d{6,12})\b`,
	)
	ukusRxPrefixedRE = regexp.MustCompile(`\b(?i:RX)-?\d{6,12}\b`)

	ukusReferralLabelledRE = regexp.MustCompile(
		`(?i:\breferral` + ukusAdminSep + `)((?:(?i:REF|INF)-?)?\d{6,12})\b`,
	)
	ukusReferralPrefixedRE = regexp.MustCompile(`\b(?i:REF|INF)-?\d{6,12}\b`)

	// Provider tax ID labels, from Presidio.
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

// ukusEINPrefixValid reports whether the first two digits are an IRS-assigned EIN
// prefix (irs.gov, "How EINs are assigned and valid EIN prefixes"). Unassigned: 00,
// 07-09, 17-19, 28-29, 49, 69-70, 78-79, 89, 96-97.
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
			{re: ukusRxBareLabelRE, group: 1, score: 0.9, cues: ukusRxCues},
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

// NewUSProviderTaxIDRecognizer detects provider EINs (US_PROVIDER_TAX_ID): only the
// XX-XXXXXXX shape, so an SSN never matches. Presidio ships it disabled; anonde hard-gates
// it on a provider label or tax cue, and unlabelled values need an IRS-listed prefix.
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
