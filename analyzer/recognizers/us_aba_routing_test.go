package recognizers

import "testing"

// Routing numbers below are generated: a random 8-digit stem in the named
// prefix range plus the 3-7-1 check digit. None was taken from a bank list.
//
//	019174008 (01) 112975502 (11) 224736888 (22) 311398498 (31)
//	631651569 (63) 804713412 (80) — all also fail the AU TFN checksum, so no
//	engine test depends on an exact 1.0 tie with AUTFNRecognizer.
//	130935731 (13) 458980536 (45) — checksum-valid, unassigned prefix.
func TestUKUSABAValid(t *testing.T) {
	for _, s := range []string{
		"019174008", "112975502", "224736888", "311398498", "631651569", "804713412",
		"0191-7400-8", "01917400-8", "0191-74008",
	} {
		if !ukusABAValid(s) {
			t.Errorf("%q: want valid", s)
		}
	}
	for _, tc := range []struct{ s, why string }{
		{"019174009", "check digit off by one"},
		{"019174018", "one digit changed"},
		{"019174080", "adjacent digits swapped"},
		{"019714008", "adjacent digits swapped"},
		{"130935731", "prefix 13 unassigned"},
		{"458980536", "prefix 45 unassigned"},
		{"01917400", "8 digits"},
		{"0191740088", "10 digits"},
		{"01917400X", "non-digit"},
	} {
		if ukusABAValid(tc.s) {
			t.Errorf("%q: want invalid (%s)", tc.s, tc.why)
		}
	}
}

func TestUKUSABAPrefixRanges(t *testing.T) {
	valid := map[int]bool{80: true}
	for p := 0; p <= 12; p++ {
		valid[p] = true
	}
	for p := 21; p <= 32; p++ {
		valid[p] = true
	}
	for p := 61; p <= 72; p++ {
		valid[p] = true
	}
	for p := 0; p <= 99; p++ {
		s := string([]byte{byte('0' + p/10), byte('0' + p%10)}) + "0000000"
		if got := ukusABAPrefixValid(s); got != valid[p] {
			t.Errorf("prefix %02d: got %v, want %v", p, got, valid[p])
		}
	}
}

func TestUSABARoutingRecognizer(t *testing.T) {
	r := NewUSABARoutingRecognizer()
	ukusRun(t, r, "ABA_ROUTING_NUMBER", []ukusCase{
		{name: "routing number", text: "Routing number: 019174008", want: []string{"019174008"}, score: 1.0},
		{name: "ABA#", text: "ABA# 112975502 for wires", want: []string{"112975502"}},
		{name: "RTN after", text: "224736888 (RTN)", want: []string{"224736888"}},
		{name: "hyphenated", text: "routing 0191-7400-8", want: []string{"0191-7400-8"}},
		{name: "thrift", text: "bank routing no 311398498", want: []string{"311398498"}},
		{name: "electronic", text: "ACH routing 631651569", want: []string{"631651569"}},
		{name: "travelers checks", text: "routing number 804713412", want: []string{"804713412"}},
		{name: "German", text: "Routingnummer 019174008", want: []string{"019174008"}},
		{name: "snake key", text: `{"routing_number":"019174008"}`, want: []string{"019174008"}},
		{name: "camel key", text: `routingNumber=019174008`, want: []string{"019174008"}},
		{name: "caps key", text: `{"ROUTINGNUMBER":"019174008"}`, want: []string{"019174008"}},
		{name: "lower key", text: `{"routingnumber":"019174008"}`, want: []string{"019174008"}},
		{name: "two numbers", text: "routing 019174008 / 112975502", want: []string{"019174008", "112975502"}},

		// The checksum alone is not enough: a cue must be near.
		{name: "no cue", text: "Order 019174008 shipped"},
		{name: "account cue only", text: "account number 019174008"},
		// Bad checksum or unassigned prefix, even with a cue.
		{name: "bad check digit", text: "routing number 019174009"},
		{name: "prefix 13", text: "routing number 130935731"},
		// Wrong shapes.
		{name: "phone", text: "routing desk 212-555-0143"},
		{name: "SSN shape", text: "routing 019-17-4008"},
		{name: "ten digits", text: "routing 0191740081"},
		{name: "embedded", text: "routing A019174008"},
		// Inside a URL the URL recognizer owns it.
		{name: "in URL", text: "routing https://bank.example/rt/019174008"},
	})
}
