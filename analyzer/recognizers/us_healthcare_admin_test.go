package recognizers

import "testing"

func TestUSPriorAuthorizationRecognizer(t *testing.T) {
	ukusRun(t, NewUSPriorAuthorizationRecognizer(), "US_PRIOR_AUTHORIZATION_NUMBER", []ukusCase{
		{name: "labelled number", text: "Prior authorization number: 123456789", want: []string{"123456789"}, score: 0.9},
		{name: "labelled #", text: "Prior Auth #: PA-1234567", want: []string{"PA-1234567"}, score: 0.9},
		{name: "preauth colon", text: "Preauthorization: 98765432", want: []string{"98765432"}, score: 0.9},
		{name: "authorization space", text: "authorization 445566778899", want: []string{"445566778899"}, score: 0.9},
		{name: "prefixed with cue", text: "Authorization approved: PA-7654321", want: []string{"PA-7654321"}, score: 0.6},
		{name: "query key", text: "prior_authorization_number=12345678", want: []string{"12345678"}, score: 0.9},
		{name: "camel key", text: `{"priorAuthId": "PA-1234567"}`, want: []string{"PA-1234567"}, score: 0.9},

		{name: "prefixed no cue", text: "ticket PA-7654321 closed"},
		{name: "five digits", text: "Prior authorization number: 12345"},
		{name: "13 digits", text: "Prior authorization number: 1234567890123"},
		{name: "label then word", text: "authorization code 123456"},
		{name: "OAuth header", text: "Authorization: Bearer abc123456"},
	})
}

func TestUSClaimNumberRecognizer(t *testing.T) {
	ukusRun(t, NewUSClaimNumberRecognizer(), "US_CLAIM_NUMBER", []ukusCase{
		{name: "claim #", text: "Claim #: 123456789012", want: []string{"123456789012"}, score: 0.9},
		{name: "claim no.", text: "CLAIM NO. CLM-12345678", want: []string{"CLM-12345678"}, score: 0.9},
		{name: "claim id", text: "claim ID 87654321", want: []string{"87654321"}, score: 0.9},
		{name: "claim No. no space", text: "Claim No.87654321", want: []string{"87654321"}, score: 0.9},
		{name: "15 digits", text: "Claim number 123456789012345", want: []string{"123456789012345"}},
		{name: "prefixed with cue", text: "billing ref CLM12345678", want: []string{"CLM12345678"}, score: 0.6},
		{name: "JSON key", text: `{"claimId":"CLM-12345678"}`, want: []string{"CLM-12345678"}, score: 0.9},

		{name: "prefixed no cue", text: "ref CLM12345678"},
		{name: "claims plural label", text: "claims 1234567 pending"},
		{name: "16 digits", text: "Claim number 1234567890123456"},
		{name: "five digits", text: "Claim 12345"},
		{name: "amount", text: "claim 1,250,000 dollars"},
	})
}

func TestUSPrescriptionNumberRecognizer(t *testing.T) {
	ukusRun(t, NewUSPrescriptionNumberRecognizer(), "US_PRESCRIPTION_NUMBER", []ukusCase{
		{name: "rx colon", text: "Rx: 1234567", want: []string{"1234567"}},
		{name: "rx blank with cue", text: "refill Rx 1234567", want: []string{"1234567"}},
		// "rx" before '=' or a blank is also a network receive counter.
		{name: "rx counter", text: "iface eth0 tx=12345678 rx=98765432 errors=0"},
		{name: "rx frames", text: "RX 1234567 frames dropped"},
		{name: "Rx #", text: "Rx #: 1234567", want: []string{"1234567"}, score: 0.9},
		{name: "RX no", text: "RX No. RX-7654321", want: []string{"RX-7654321"}, score: 0.9},
		{name: "prescription number", text: "Prescription number 2468013579", want: []string{"2468013579"}, score: 0.9},
		{name: "prefixed with cue", text: "pharmacy refill Rx7654321", want: []string{"Rx7654321"}, score: 0.6},
		{name: "snake key", text: `{"rx_number": "1234567"}`, want: []string{"1234567"}, score: 0.9},

		{name: "prefixed no cue", text: "model Rx7654321"},
		{name: "rx then word", text: "Rx refill 1234567"},
	})
}

func TestUSReferralNumberRecognizer(t *testing.T) {
	ukusRun(t, NewUSReferralNumberRecognizer(), "US_REFERRAL_NUMBER", []ukusCase{
		{name: "referral number", text: "Referral number: 12345678", want: []string{"12345678"}, score: 0.9},
		{name: "referral prefixed", text: "referral # REF-1234567", want: []string{"REF-1234567"}, score: 0.9},
		{name: "infusion", text: "infusion referral INF-7654321", want: []string{"INF-7654321"}, score: 0.9},
		{name: "prefixed with cue", text: "specialty REF7654321 sent", want: []string{"REF7654321"}, score: 0.6},

		{name: "prefixed no cue", text: "order REF-7654321 shipped"},
	})
}

func TestUSProviderTaxIDRecognizer(t *testing.T) {
	ukusRun(t, NewUSProviderTaxIDRecognizer(), "US_PROVIDER_TAX_ID", []ukusCase{
		{name: "billing provider tax id", text: "Billing provider tax ID: 12-3456789", want: []string{"12-3456789"}, score: 0.9},
		{name: "provider EIN", text: "provider EIN 46-1234567", want: []string{"46-1234567"}, score: 0.9},
		{name: "camel key", text: `"billingProviderTaxId": "12-3456789"`, want: []string{"12-3456789"}, score: 0.9},
		{name: "cue only", text: "Federal tax ID 98-7654321", want: []string{"98-7654321"}, score: 0.6},

		// After a label any prefix counts: the IRS adds prefixes over time.
		{name: "labelled prefix 07", text: "Billing provider tax ID: 07-1234567", want: []string{"07-1234567"}, score: 0.9},
		// Without a label, prefixes the IRS does not list are dropped.
		{name: "prefix 00", text: "federal tax id 00-1234567"},
		{name: "prefix 07", text: "employer identification 07-1234567"},
		{name: "prefix 89", text: "tax id 89-1234567"},
		{name: "prefix 97", text: "tax id 97-1234567"},
		// SSN shape and no cue.
		{name: "SSN shape", text: "tax id 123-45-6789"},
		{name: "no cue", text: "part 12-3456789 shipped"},
	})
}

func TestUKUSEINPrefixValid(t *testing.T) {
	invalid := map[int]bool{0: true, 7: true, 8: true, 9: true, 17: true, 18: true, 19: true,
		28: true, 29: true, 49: true, 69: true, 70: true, 78: true, 79: true, 89: true, 96: true, 97: true}
	for p := 0; p <= 99; p++ {
		s := string([]byte{byte('0' + p/10), byte('0' + p%10)}) + "-1234567"
		if got := ukusEINPrefixValid(s); got == invalid[p] {
			t.Errorf("prefix %02d: valid=%v, want %v", p, got, !invalid[p])
		}
	}
}
