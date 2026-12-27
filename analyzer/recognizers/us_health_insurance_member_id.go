package recognizers

import (
	"regexp"
	"strings"
)

// US member (subscriber) IDs are payer-assigned with no national syntax. The CMS sample
// card labels a "member number"; Medicaid T-MSIS MEMBER-ID (TPL003036) is X(20), so at
// most 20 characters.
//
// The value shape is Presidio's: 1-5 letters, an optional hyphen, 5-14 letters or digits,
// 6-20 in all, at least one digit; purely numeric IDs are out of scope.
//
// After a member label any case passes. With only a cue nearby the value must be upper
// case with at least five digits, which keeps out "COVID19" and "B2B" but not "ISO27001"
// or "JIRA-123456".
const ukusMemberIDValueRE = `[A-Z]{1,5}-?[A-Z0-9]{5,14}`

var (
	// Labels like "Member ID:", "Subscriber #:", "Policy number" and key forms (member_id,
	// memberId=, POLICY_NO), case-insensitive; group 1 is the value. "Insurance number" is
	// not a label: in the UK it is the NINO, owned by UKNINORecognizer.
	ukusMemberIDLabelledRE = regexp.MustCompile(
		`(?i:\b(?:member|subscriber|enrollee|policy|insured)` +
			`[\s_]*(?:id(?:entification|entifier)?|number|no\.?|#)(?:[\s_]*(?:number|no\.?|#))?` +
			`["']?\s*[:#=]?\s*["']?)` +
			`\b((?i:` + ukusMemberIDValueRE + `))\b`,
	)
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
// (US_HEALTH_INSURANCE_MEMBER_ID). English only, like the other US healthcare recognizers.
//
// Scores:
//   - 0.9 after a member/subscriber/policy label: beats the generic patterns
//     (DEClinicalID 0.85, boosted MedicalLicense 0.85), below checksum recognizers (1.0).
//   - 0.45 with only a cue nearby: the shape also matches passport, licence and NINO
//     numbers, so it must lose to their recognizers and only fill gaps.
func NewUSHealthInsuranceMemberIDRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USHealthInsuranceMemberIDRecognizer",
		entity:    "US_HEALTH_INSURANCE_MEMBER_ID",
		languages: []string{"en"},
		patterns: []ukusPattern{
			{re: ukusMemberIDLabelledRE, group: 1, score: 0.9, valid: ukusMemberIDLabelledValid},
			{re: ukusMemberIDBareRE, score: 0.45, cues: ukusMemberIDCues, valid: ukusMemberIDBareValid},
		},
	}
}
