package presidiocompat

import (
	"sort"
	"unicode/utf8"
)

// Offsets on the wire are Unicode code points: Presidio is Python, and a
// Python str index counts code points. anonde's analyzer works in UTF-8
// byte offsets. Every offset crossing the boundary of this package goes
// through one of the converters below; nothing else in the package does
// offset arithmetic across the two spaces.
//
// Both converters make one pass over the text for any number of offsets,
// so a request with many findings costs O(len(text) + k log k), not
// O(len(text) * k), and no per-rune table is allocated.

// runeToByteOffsets converts code-point offsets into byte offsets of
// text, in the order given. Offsets past the end clamp to len(text),
// which reproduces Python slice semantics; callers that must reject
// out-of-range offsets check them against utf8.RuneCountInString first.
// Negative offsets clamp to 0.
func runeToByteOffsets(text string, offs []int) []int {
	out := make([]int, len(offs))
	if len(offs) == 0 {
		return out
	}
	order := sortedOrder(offs)
	byteAt, runeAt := 0, 0
	for _, i := range order {
		want := offs[i]
		if want < 0 {
			want = 0
		}
		for runeAt < want && byteAt < len(text) {
			_, size := utf8.DecodeRuneInString(text[byteAt:])
			byteAt += size
			runeAt++
		}
		out[i] = byteAt
	}
	return out
}

// byteSpanToRunes converts byte spans into code-point spans. A start that
// falls inside a multi-byte character moves back to that character's
// first code point and an end inside one moves forward past it, so the
// converted span always covers every byte of the original span (widening,
// never shrinking: a narrowed span would leave a fragment unredacted).
func byteSpansToRunes(text string, spans [][2]int) [][2]int {
	out := make([][2]int, len(spans))
	if len(spans) == 0 {
		return out
	}
	// Flatten to one offset list: even index = start (floor), odd = end
	// (ceil).
	flat := make([]int, 0, 2*len(spans))
	for _, sp := range spans {
		flat = append(flat, sp[0], sp[1])
	}
	order := sortedOrder(flat)
	conv := make([]int, len(flat))
	byteAt, runeAt := 0, 0
	for _, i := range order {
		want := flat[i]
		if want < 0 {
			want = 0
		}
		// Advance over every character that ends at or before want.
		for byteAt < len(text) {
			_, size := utf8.DecodeRuneInString(text[byteAt:])
			if byteAt+size > want {
				break
			}
			byteAt += size
			runeAt++
		}
		switch {
		case want <= byteAt || byteAt >= len(text):
			// On a character boundary (or past the end).
			conv[i] = runeAt
		case i%2 == 0:
			// Start inside the character that begins at byteAt.
			conv[i] = runeAt
		default:
			// End inside the character that begins at byteAt: include it.
			conv[i] = runeAt + 1
		}
	}
	for k := range spans {
		out[k] = [2]int{conv[2*k], conv[2*k+1]}
	}
	return out
}

// sortedOrder returns the indices of offs ordered by value, so a single
// forward sweep can resolve them all.
func sortedOrder(offs []int) []int {
	order := make([]int, len(offs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return offs[order[a]] < offs[order[b]] })
	return order
}
