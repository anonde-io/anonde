package recognizers

import (
	"regexp"
	"strings"
)

// US health insurance member (subscriber) IDs are payer-assigned and have no
// national syntax. What the sources fix:
//
//   - CMS sample insurance card (cms.gov, 11818-sample-insurance-card-english.pdf)
//     labels the payer-assigned "member number" on the card.
//   - Medicaid T-MSIS data dictionary, element TPL003036 MEMBER-ID: "Member
//     identification number as it appears on the card issued by the TPL
//     insurance carrier", X(20), so at most 20 characters.
//
// Everything else is a heuristic. The value shape follows Presidio's
// us_health_insurance_member_id_recognizer: 1-5 letters, an optional hyphen,
// then 5-14 letters or digits, 6-20 characters in all, with at least one
// digit. Purely numeric member IDs are out of scope, as in Presidio: they are
// indistinguishable from any other number.
//
// After a member label that is all (the label carries the precision, and
// Presidio matches any case). With only a cue nearby, the value must also be
// upper case, as cards print it, and hold at least five digits. That keeps
// most words with a few digits out ("COVID19", "B2B", "ISO9001"), but not
// all of them: a standard number with five digits ("ISO27001") or a ticket
// key ("JIRA-123456") still passes next to a cue such as "insurance".
const ukusMemberIDValueRE = `[A-Z]{1,5}-?[A-Z0-9]{5,14}`

var (
	// "Member ID: XYZ123456789", "Member ID Number: XYZ123456789",
	// "Subscriber #: W123456789", "Policy number XYZ1234567", and the key
	// forms "member_id": "...", memberId=..., POLICY_NO. Case-insensitive;
	// group 1 is the value. "Insurance number" is not a label: in the UK it
	// is the National Insurance number, which UKNINORecognizer owns.
	ukusMemberIDLabelledRE = regexp.MustCompile(
		`(?i:\b(?:member|subscriber|enrollee|policy|insured)` +
			`[\s_]*(?:id(?:entification|entifier)?|number|no\.?|#)(?:[\s_]*(?:number|no\.?|#))?` +
			`["']?\s*[:#=]?\s*["']?)` +
			`\b((?i:` + ukusMemberIDValueRE + `))\b`,
	)
	// The bare value, kept only near a health-insurance cue.
	ukusMemberIDBareRE = regexp.MustCompile(`\b` + ukusMemberIDValueRE + `\b`)
)

// ukusMemberIDCues are Presidio's context words plus close variants. Bare
// "policy" is left out: "privacy policy" boilerplate sits next to all kinds
// of codes. "Policy number" still works through the labelled pattern.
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

// NewUSHealthInsuranceMemberIDRecognizer detects US health insurance member
// IDs (US_HEALTH_INSURANCE_MEMBER_ID). English only: the labels and cues are
// US English, like the other US healthcare recognizers.
//
// Scores:
//   - 0.9 when a member/subscriber/policy label directly precedes the value.
//     That beats every generic pattern on the same span, including
//     DEClinicalIDRecognizer's "ID"-anchored 0.85 and MedicalLicenseRecognizer
//     boosted to 0.85, and stays below the checksum recognizers (US DEA,
//     UK NINO, IBAN at 1.0).
//   - 0.45 when only a cue sits nearby. The bare shape also matches passport,
//     licence and national-insurance numbers, so it must lose to their own
//     recognizers (US passport 0.5, medical licence 0.5, UK driving licence
//     0.85, UK NINO 1.0) and only fill gaps none of them covers.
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
