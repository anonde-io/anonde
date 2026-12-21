package content

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckDenyListPlacement(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		deny    []string
		wantErr bool
	}{
		{"no deny list", "STRAẞE STARFLEET", nil, false},
		{"ascii text", "Projekt STARFLEET startet", []string{"starfleet"}, false},
		{"umlauts keep their length", "Müller über STARFLEET", []string{"starfleet"}, false},
		{"sharp s capital before term", "STRAẞE: Projekt STARFLEET", []string{"starfleet"}, true},
		{"dotted capital I before term", "İstanbul STARFLEET", []string{"starfleet"}, true},
		{"kelvin sign before term", "\u212a STARFLEET", []string{"starfleet"}, true},
		{"growing rune before term", "Ⱥ STARFLEET", []string{"starfleet"}, true},
		{"invalid byte before term", "\xff STARFLEET", []string{"starfleet"}, true},
		{"term itself contains the rune", "STRAẞE", []string{"straße"}, true},
		{"shift rune but no term hit", "STRAẞE: Projekt STARFLEET", []string{"enterprise"}, false},
		{"blank entries ignored", "STRAẞE STARFLEET", []string{"", "   "}, false},
		{"term matched case-insensitively", "İ starFLEET", []string{"  StarFleet "}, true},
	}
	for _, tc := range cases {
		err := CheckDenyListPlacement(tc.text, tc.deny)
		if tc.wantErr != (err != nil) {
			t.Fatalf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
		if err != nil && !errors.Is(err, ErrDenyListUnplaceable) {
			t.Fatalf("%s: err %v does not wrap ErrDenyListUnplaceable", tc.name, err)
		}
	}
}

// TestHasLowerCaseLengthShift_MatchesStringsToLower proves the guard's
// predicate against the function whose offsets it protects, for every
// Unicode scalar value and for an invalid byte: strings.ToLower changes
// the byte length of exactly the runes the predicate flags.
func TestHasLowerCaseLengthShift_MatchesStringsToLower(t *testing.T) {
	var buf [utf8.UTFMax]byte
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		s := string(buf[:utf8.EncodeRune(buf[:], r)])
		want := len(strings.ToLower(s)) != len(s)
		if got := hasLowerCaseLengthShift(s); got != want {
			t.Fatalf("U+%04X: hasLowerCaseLengthShift = %v, strings.ToLower length change = %v", r, got, want)
		}
	}
	if !hasLowerCaseLengthShift("ok \xff") {
		t.Fatal("an invalid byte becomes 3-byte U+FFFD under strings.ToLower; must be flagged")
	}
	if hasLowerCaseLengthShift("\uFFFD") {
		t.Fatal("a valid U+FFFD keeps its length; must not be flagged")
	}
}
