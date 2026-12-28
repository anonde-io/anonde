package recognizers

import "testing"

// Driver numbers below are built from INS57P's layout, not copied from any
// licence: WALKE (surname field) + 8 03 21 4 (1984-03-21) + JD + 9AB.
func TestUKDrivingLicenceRecognizer(t *testing.T) {
	r := NewUKDrivingLicenceRecognizer()
	ukusRun(t, r, "UK_DRIVING_LICENCE", []ukusCase{
		{name: "no-break spaces", text: "Driving licence WALKE\u00a0803214\u00a0JD\u00a09AB", want: []string{"WALKE\u00a0803214\u00a0JD\u00a09AB"}},
		{name: "glued lower case", text: "driving licence walke803214jd9ab", want: []string{"walke803214jd9ab"}},
		// Spaced, the shape fits four prose words.
		{name: "prose words", text: "I renewed my license, then took the train 103194 at 5pm"},
		{name: "male", text: "Driving licence number: WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}, score: 0.85},
		{name: "female month+50", text: "driver's licence WALKE853214JD9AB", want: []string{"WALKE853214JD9AB"}},
		{name: "short surname 9-padded", text: "DVLA driver number LEE99712099A99XY", want: []string{"LEE99712099A99XY"}},
		{name: "one initial", text: "licence: WALKE803214J99AB", want: []string{"WALKE803214J99AB"}},
		{name: "card spacing", text: "Driving licence WALKE 803214 JD 9AB 35", want: []string{"WALKE 803214 JD 9AB"}},
		{name: "29 February", text: "licence no WALKE802294JD9AB", want: []string{"WALKE802294JD9AB"}},
		{name: "German cue", text: "Britischer Führerschein: WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}},
		{name: "snake key", text: `{"driver_license": "WALKE803214JD9AB"}`, want: []string{"WALKE803214JD9AB"}},
		{name: "licence number key", text: `{"licence_number":"WALKE803214JD9AB"}`, want: []string{"WALKE803214JD9AB"}},
		{name: "lower case", text: "Driving licence walke803214jd9ab", want: []string{"walke803214jd9ab"}},
		{name: "caps key", text: `{"DRIVERLICENSE": "WALKE 803214 JD 9AB"}`, want: []string{"WALKE 803214 JD 9AB"}},
		{name: "glued key", text: `{"driverslicense":"WALKE803214JD9AB"}`, want: []string{"WALKE803214JD9AB"}},
		{name: "German abbreviation", text: "Führerscheinnr.: WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}},
		{name: "German ASCII", text: "Fuehrerschein-Nr.: WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}},
		{name: "French cue", text: "Permis de conduire : WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}},
		{name: "Spanish cue", text: "Permiso de conducir británico WALKE803214JD9AB", want: []string{"WALKE803214JD9AB"}},

		// Group B must be a possible birth date.
		{name: "month 13", text: "Driving licence WALKE813214JD9AB"},
		{name: "month 63", text: "Driving licence WALKE863214JD9AB"},
		{name: "month 00", text: "Driving licence WALKE800214JD9AB"},
		{name: "day 32", text: "Driving licence WALKE803324JD9AB"},
		{name: "30 February", text: "Driving licence WALKE802304JD9AB"},
		{name: "31 April", text: "Driving licence WALKE804314JD9AB"},
		// Surname field: letters, then 9-padding only.
		{name: "9 inside surname", text: "Driving licence WA9KE803214JD9AB"},
		// No cue.
		{name: "no cue", text: "token WALKE803214JD9AB in a log"},
		// Wrong length / case / embedded.
		{name: "15 chars", text: "Driving licence WALKE803214JD9A"},
		// Upper-case letters inside the surname field still need the date.
		{name: "lower month 13", text: "Driving licence walke813214jd9ab"},
		{name: "embedded", text: "Driving licence XWALKE803214JD9AB"},
	})
}
