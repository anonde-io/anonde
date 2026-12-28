package recognizers

import "testing"

func TestUSHealthInsuranceMemberIDRecognizer(t *testing.T) {
	r := NewUSHealthInsuranceMemberIDRecognizer()
	ukusRun(t, r, "US_HEALTH_INSURANCE_MEMBER_ID", []ukusCase{
		{name: "policy number", text: "Policy number: XYZ123456", want: []string{"XYZ123456"}},
		{name: "policy id with cue", text: "Insurance Policy ID: XYZ123456", want: []string{"XYZ123456"}},
		// "Policy ID" alone also names cloud and IAM policies.
		{name: "policy id", text: "Policy ID: AB12345 attached to role"},
		// Labelled: 0.9.
		{name: "member ID", text: "Member ID: XYZ123456789", want: []string{"XYZ123456789"}, score: 0.9},
		{name: "member ID number", text: "Member ID Number: W123456789", want: []string{"W123456789"}, score: 0.9},
		{name: "subscriber #", text: "Subscriber #: HPX-90817265", want: []string{"HPX-90817265"}, score: 0.9},
		{name: "policy number", text: "policy number ABC1234567", want: []string{"ABC1234567"}, score: 0.9},
		{name: "upper-case label", text: "MEMBER NO. QRS55512345", want: []string{"QRS55512345"}, score: 0.9},
		// After a label, any case and a single digit are enough.
		{name: "labelled four digits", text: "Member ID: ABCD1234", want: []string{"ABCD1234"}, score: 0.9},
		{name: "labelled lower case", text: "member id: xyz123456789", want: []string{"xyz123456789"}, score: 0.9},
		// Key forms.
		{name: "snake key", text: `{"member_id": "XYZ123456789"}`, want: []string{"XYZ123456789"}, score: 0.9},
		{name: "camel key", text: `{"memberId":"XYZ123456789"}`, want: []string{"XYZ123456789"}, score: 0.9},
		{name: "yaml key", text: `policy_number: "A987654321"`, want: []string{"A987654321"}, score: 0.9},
		{name: "query", text: "subscriber_no=HPX90817265", want: []string{"HPX90817265"}, score: 0.9},
		// Cue nearby but no label: 0.45.
		{name: "cue only", text: "insurance card shows XYZ123456789", want: []string{"XYZ123456789"}, score: 0.45},
		{name: "cue after", text: "XYZ123456789 is the subscriber", want: []string{"XYZ123456789"}, score: 0.45},

		// Fewer than five digits: words and codes with a few digits.
		{name: "COVID19", text: "insurance policy covers COVID19"},
		{name: "ISO9001", text: "insurance provider is ISO9001 certified"},
		{name: "labelled no digit", text: "Member ID: REQUIRED"},
		{name: "labelled word", text: "Member ID required for login"},
		// Without a label: upper case and five digits.
		{name: "bare four digits", text: "insurance card ABCD1234"},
		{name: "bare lower case", text: "insurance card xyz123456789"},
		// "policy" alone is not a cue ("privacy policy" boilerplate).
		{name: "privacy policy", text: "See our privacy policy, ref ABC123456"},
		// Too long (T-MSIS caps MEMBER-ID at 20 characters).
		{name: "21 chars", text: "Member ID: ABCDE1234567890123456"},
		// Starts with a digit / purely numeric (out of scope).
		{name: "numeric", text: "Member ID: 123456789"},
		{name: "digit first", text: "Member ID: 1EG4TE5MK73"},
		// No label and no cue.
		{name: "no cue", text: "build XYZ123456789 deployed"},
		// "Insurance number" is not a member label (UK National Insurance).
		// The cue path still sees "insurance", so it reports at 0.45, and
		// UKNINORecognizer (1.0) wins in the engine (uk_engine_test.go).
		{name: "national insurance", text: "National Insurance number AB123456C", want: []string{"AB123456C"}, score: 0.45},
	})
}
