package content

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrDenyListUnplaceable is returned by CheckDenyListPlacement when a
// deny_list term occurs in text whose lower-casing changes byte length.
//
// The analyzer finds deny_list terms by searching strings.ToLower(text)
// and reports the hit's offsets in that lower-cased copy. strings.ToLower
// keeps byte offsets only while every rune lower-cases to a rune of the
// same UTF-8 length. A few do not: "ẞ" (3 bytes) → "ß" (2), "İ" (2) →
// "i" (1), "Ⱥ" (2) → "ⱥ" (3), and an invalid byte becomes U+FFFD (3).
// After such a rune every deny_list span is shifted, so the anonymizer
// would leave part of the term in clear text (for "STRAẞE: STARFLEET"
// it redacts " STARFLEE" and leaks the final "T"). Refusing the request
// is the only safe answer until the analyzer maps those offsets back.
var ErrDenyListUnplaceable = errors.New("deny_list: a term occurs in text containing a character whose lower-case form has a different byte length (for example ẞ or İ), so its position cannot be reported exactly")

// CheckDenyListPlacement returns ErrDenyListUnplaceable when a deny_list
// term occurs in text and text contains a rune whose lower-case form has
// a different UTF-8 length (see ErrDenyListUnplaceable). It returns nil
// whenever the analyzer's deny_list offsets are exact: no terms, no such
// rune, or no term occurring at all.
//
// Call it with the exact string handed to analyzer.Analyze. Cost on the
// common path is one pass over the text with an ASCII fast path; the
// lower-cased search only runs when such a rune is present.
func CheckDenyListPlacement(text string, deny []string) error {
	if len(deny) == 0 || !hasLowerCaseLengthShift(text) {
		return nil
	}
	lower := strings.ToLower(text)
	for _, raw := range deny {
		needle := strings.ToLower(strings.TrimSpace(raw))
		if needle == "" {
			continue
		}
		if strings.Contains(lower, needle) {
			return fmt.Errorf("%w; remove the term from deny_list or the character from the content", ErrDenyListUnplaceable)
		}
	}
	return nil
}

// hasLowerCaseLengthShift reports whether strings.ToLower(s) would move
// any byte offset: some rune (or invalid byte, which strings.ToLower
// turns into the 3-byte U+FFFD) lower-cases to a different UTF-8 length.
// It mirrors strings.ToLower, which maps every rune through
// unicode.ToLower once the string is not pure ASCII.
func hasLowerCaseLengthShift(s string) bool {
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, width := utf8.DecodeRuneInString(s[i:])
		if utf8.RuneLen(unicode.ToLower(r)) != width {
			return true
		}
		i += width
	}
	return false
}
