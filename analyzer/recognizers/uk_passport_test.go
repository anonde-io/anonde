package recognizers

import "testing"

func TestUKPassportRecognizer(t *testing.T) {
	r := NewUKPassportRecognizer()
	ukusRun(t, r, "UK_PASSPORT", []ukusCase{
		// A year or a count before the number is no phone prefix.
		{name: "after year", text: "Reisepass ausgestellt 2019 673293803", want: []string{"673293803"}},
		{name: "after count", text: "Reisepass 2 673293803", want: []string{"673293803"}},
		{name: "sentence end", text: "Reisepass: 673293803.Gültig bis 2031", want: []string{"673293803"}},
		{name: "passport number", text: "Passport number: 673293803", want: []string{"673293803"}, score: 0.8},
		{name: "british passport", text: "British passport 512730468 issued by HMPO", want: []string{"512730468"}},
		{name: "after the number", text: "673293803 (UK passport)", want: []string{"673293803"}},
		{name: "German cue", text: "Reisepass-Nr. 673293803", want: []string{"673293803"}},
		{name: "German compound", text: "Reisepassnummer: 673293803", want: []string{"673293803"}},

		// No passport cue: nine digits alone are not a passport.
		{name: "no cue", text: "Order 673293803 shipped"},
		{name: "routing cue only", text: "Routing number 019174008"},
		// Not nine digits.
		{name: "eight digits", text: "Passport number: 67329380"},
		{name: "ten digits", text: "Passport number: 6732938031"},
		{name: "grouped", text: "Passport number: 673 293 803"},
		// The thin-film patch serial (3 letters + 4 digits) is not the number.
		{name: "patch serial", text: "passport patch ABC1234"},
		// Presidio's two-letter shape is not a UK passport number per HMPO.
		{name: "letter prefix", text: "passport number AB1234567"},
		// Part of a longer token, such as the tail of a phone number next to
		// a passport field.
		{name: "embedded", text: "passport X673293803"},
		{name: "phone tail", text: "Passport: 512730468 - Telephone: +999 123456789", want: []string{"512730468"}},
		{name: "dotted phone", text: "Passport: 512730468, Tel 0099.123456789", want: []string{"512730468"}},
		{name: "abbreviated label", text: "Passport No.512730468", want: []string{"512730468"}},
		{name: "snake key", text: `{"passport_number":"512730468"}`, want: []string{"512730468"}},
		{name: "camel key", text: `{"passportNo": "512730468"}`, want: []string{"512730468"}},
		{name: "caps key", text: `{"PASSPORTNUMBER":"512730468"}`, want: []string{"512730468"}},
		{name: "caps no key", text: `{"PASSPORTNO":"512730468"}`, want: []string{"512730468"}},
		{name: "German abbreviation", text: "Reisepassnr. 512730468", want: []string{"512730468"}},
		{name: "French cue", text: "Numéro de passeport : 512730468", want: []string{"512730468"}},
		{name: "Spanish cue", text: "Pasaporte británico 512730468", want: []string{"512730468"}},
		// A year in brackets before the number is not a phone prefix.
		{name: "after year", text: "Reisepass (gültig bis 2031) 512730468", want: []string{"512730468"}},
	})
}
