package recognizers

import (
	"regexp"
	"strings"
)

// US member IDs are payer-assigned with no national syntax; Medicaid T-MSIS MEMBER-ID is
// X(20). Value shape is Presidio's: 6-20 chars with at least one digit. After a member label
// any case passes; with only a cue nearby it must be upper case with 5+ digits.
const ukusMemberIDValueRE = `[A-Z]{1,5}-?[A-Z0-9]{5,14}`

// ukusMemberIDLabel matches head (a label word and its ID marker), an optional second
// marker and separator, then the value as group 1.
func ukusMemberIDLabel(head string) *regexp.Regexp {
	return regexp.MustCompile(
		`(?i:\b(?:` + head + `)(?:[\s_]*(?:number|no\.?|#))?` +
			`["']?\s*[:#=]?\s*["']?)` +
			`\b((?i:` + ukusMemberIDValueRE + `))\b`,
	)
}

const ukusMemberIDIDMarker = `[\s_]*id(?:entification|entifier)?`

var (
	// Labels like "Member ID:", "Subscriber #:", "Policy number" and key forms
	// (member_id, memberId=, POLICY_NO), case-insensitive. "Insurance number" is not a
	// label: in the UK it is the NINO, owned by UKNINORecognizer.
	ukusMemberIDLabelledRE = ukusMemberIDLabel(
		`(?:member|subscriber|enrollee|insured)(?:` + ukusMemberIDIDMarker + `|[\s_]*(?:number|no\.?|#))` +
			`|policy[\s_]*(?:number|no\.?|#)`,
	)
	// "Policy ID" also names cloud and IAM policies, so it needs a health-insurance
	// cue nearby.
	ukusMemberIDPolicyIDRE = ukusMemberIDLabel(`policy` + ukusMemberIDIDMarker)
	// The bare value, kept only near a health-insurance cue.
	ukusMemberIDBareRE = regexp.MustCompile(`\b` + ukusMemberIDValueRE + `\b`)
)

// ukusMemberIDCues are Presidio's context words plus close variants. Bare "policy" is
// left out ("privacy policy" boilerplate); "Policy number" works via the labelled pattern.
var ukusMemberIDCues = []string{
	"member", "members", "subscriber", "insurance", "insured", "policyholder",
	"health plan", "enrollee", "payer", "payor",
}

// ukusMemberIDLabelledValid enforces the T-MSIS length cap and Presidio's
// one-digit floor.
func ukusMemberIDLabelledValid(s string) bool {
	return len(s) >= 6 && len(s) <= 20 && countDigits(s) >= 1
}

// ukusMemberIDBareValid adds the five-digit floor for unlabelled values.
func ukusMemberIDBareValid(s string) bool {
	return len(s) >= 6 && len(s) <= 20 && countDigits(strings.ReplaceAll(s, "-", "")) >= 5
}

// NewUSHealthInsuranceMemberIDRecognizer detects US health insurance member IDs
// (US_HEALTH_INSURANCE_MEMBER_ID). Scores 0.9 after a member label, 0.45 with only a cue
// nearby so that passport, licence and NINO recognizers win on the overlapping shape.
func NewUSHealthInsuranceMemberIDRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USHealthInsuranceMemberIDRecognizer",
		entity:    "US_HEALTH_INSURANCE_MEMBER_ID",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusMemberIDLabelledRE, group: 1, score: 0.9, valid: ukusMemberIDLabelledValid},
			{re: ukusMemberIDPolicyIDRE, group: 1, score: 0.9, cues: ukusMemberIDCues, valid: ukusMemberIDLabelledValid},
			{re: ukusMemberIDBareRE, score: 0.45, cues: ukusMemberIDCues, valid: ukusMemberIDBareValid},
		},
	}
}
