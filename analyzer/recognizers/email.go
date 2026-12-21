package recognizers

import "regexp"

// emailRE matches an e-mail address. It has two alternatives; at each
// position the first one that matches wins, and the leftmost position wins
// overall, so a match starts where the earlier of the two would.
//
//  1. Internationalised (RFC 6531; RFC 5890 U-labels in the domain): the
//     local part is a dot-atom of letters, combining marks and digits of
//     any script plus "_ % + -", starting with a letter, digit or "_"; the
//     domain labels take the same letters; the top-level domain stays ASCII.
//     A dot-atom has no empty part, so this alternative never crosses "..".
//  2. The ASCII pattern anonde has always used, unchanged, so ASCII text
//     gives exactly the spans it gave before.
//
// Go's "\b" knows only ASCII word characters, so the ASCII pattern alone
// starts a match after the last non-ASCII letter: "aurélien.rime@…" was
// found as "lien.rime@…" and "auré" stayed in clear text. A domain with a
// non-ASCII label ("jan@müller.de") was not found at all.
var emailRE = regexp.MustCompile(`(?i)` +
	`[\p{L}\p{N}_][\p{L}\p{M}\p{N}_%+\-]*(?:\.[\p{L}\p{M}\p{N}_%+\-]+)*@[\p{L}\p{M}\p{N}.\-]+\.[a-zA-Z]{2,}\b` +
	`|` +
	`\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`)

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
