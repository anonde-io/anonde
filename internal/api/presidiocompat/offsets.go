package presidiocompat

import (
	"sort"
	"unicode/utf8"
)

// Wire offsets are Unicode code points (Python str indexes); anonde's
// analyzer uses UTF-8 byte offsets. Every conversion goes through the
// converters below, each one pass over the text: O(len(text) + k log k).

// runeToByteOffsets converts code-point offsets to byte offsets, in order.
// Offsets past the end clamp to len(text) (Python slices), negatives to 0;
// callers that must reject out-of-range offsets check first.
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

// byteSpansToRunes converts byte spans to code-point spans, widening one that
// cuts a multi-byte character (a narrowed span would leave a fragment
// unredacted).
func byteSpansToRunes(text string, spans [][2]int) [][2]int {
	out := make([][2]int, len(spans))
	if len(spans) == 0 {
		return out
	}
	// Flat list: even index = start (floor), odd = end (ceil).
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
			conv[i] = runeAt
		case i%2 == 0:
			conv[i] = runeAt
		default:
			conv[i] = runeAt + 1
		}
	}
	for k := range spans {
		out[k] = [2]int{conv[2*k], conv[2*k+1]}
	}
	return out
}

func sortedOrder(offs []int) []int {
	order := make([]int, len(offs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return offs[order[a]] < offs[order[b]] })
	return order
}
