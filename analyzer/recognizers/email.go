package recognizers

import "regexp"

// emailRE matches an e-mail address whose local part and domain labels may
// hold letters, combining marks and digits of any script (RFC 6531,
// internationalised e-mail; RFC 5890, IDNA U-labels); the top-level domain
// stays ASCII.
//
// The local part starts at a letter, digit or "_". The leftmost-first match
// therefore starts at the first such character of the run before the "@",
// so leading ". % + -" stay outside the span, exactly as the ASCII "\b" that
// used to open the pattern kept them out. Go's "\b" knows only ASCII word
// characters, so with it a match could start after the last non-ASCII
// letter: "aurélien.rime@…" was found as "lien.rime@…" and "auré" stayed in
// clear text.
var emailRE = regexp.MustCompile(`(?i)[\p{L}\p{N}_][\p{L}\p{M}\p{N}._%+\-]*@[\p{L}\p{M}\p{N}.\-]+\.[a-zA-Z]{2,}\b`)

// NewEmailRecognizer detects EMAIL_ADDRESS entities.
func NewEmailRecognizer() *PatternRecognizer {
	return NewPatternRecognizerWithContext(
		"EmailRecognizer",
		[]string{"EMAIL_ADDRESS"},
		[]string{"*"},
		[]namedPattern{{re: emailRE, score: 1.0}},
		[]string{"email", "e-mail", "mail", "address", "sender", "recipient"},
	)
}
