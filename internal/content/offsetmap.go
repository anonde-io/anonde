package content

import (
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// OffsetMap translates byte offsets in a derived string (ANSI-stripped,
// UTF-8-repaired, JSON-unescaped or lower-cased text) back to the string
// it was derived from. Bytes outside every edit were copied 1:1. A span
// that starts or ends inside an edit (for example inside the two bytes
// "\n" decoded from the source escape `\n`) is widened to cover the
// whole source of that edit, so a mapped span never covers less of the
// source than the derived span covered of the derived text.
//
// A nil *OffsetMap is the identity.
type OffsetMap struct {
	// base is the source offset of derived byte 0 when no edit precedes it.
	base  int
	edits []offsetEdit
}

// offsetEdit records that derived bytes [dst, dst+dstLen) came from source
// bytes [src, src+srcLen). dstLen == 0 is a removal (an escape sequence).
// Edits are appended in source order, so dst is non-decreasing.
type offsetEdit struct{ dst, dstLen, src, srcLen int }

// ShiftMap returns the map for a substring that starts at byte k of its
// source: derived offset x is source offset k+x.
func ShiftMap(k int) *OffsetMap { return &OffsetMap{base: k} }

func (m *OffsetMap) add(dst, dstLen, src, srcLen int) {
	m.edits = append(m.edits, offsetEdit{dst, dstLen, src, srcLen})
}

// lastAtOrBefore returns the index of the last edit with dst <= x, or -1.
func (m *OffsetMap) lastAtOrBefore(x int) int {
	return sort.Search(len(m.edits), func(i int) bool { return m.edits[i].dst > x }) - 1
}

// Start maps the start offset of a span.
func (m *OffsetMap) Start(x int) int {
	if m == nil {
		return x
	}
	i := m.lastAtOrBefore(x)
	if i < 0 {
		return m.base + x
	}
	e := m.edits[i]
	if x < e.dst+e.dstLen {
		return e.src
	}
	return e.src + e.srcLen + (x - e.dst - e.dstLen)
}

// End maps the exclusive end offset of a non-empty span: the source end of
// the derived byte y-1.
func (m *OffsetMap) End(y int) int {
	if m == nil {
		return y
	}
	if y <= 0 {
		return m.Start(y)
	}
	z := y - 1
	i := m.lastAtOrBefore(z)
	if i < 0 {
		return m.base + y
	}
	e := m.edits[i]
	if z < e.dst+e.dstLen {
		return e.src + e.srcLen
	}
	return e.src + e.srcLen + (z - e.dst - e.dstLen) + 1
}

// OffsetChain composes maps, innermost (the string the offsets refer to)
// first. Nil entries are identities.
type OffsetChain []*OffsetMap

// Span maps [start, end) through every map in the chain.
func (c OffsetChain) Span(start, end int) (int, int) {
	for _, m := range c {
		start, end = m.Start(start), m.End(end)
	}
	return start, end
}

// StripANSIMapped returns StripANSI(s) and the map back to s.
func StripANSIMapped(s string) (string, *OffsetMap) {
	if !strings.ContainsRune(s, 0x1b) {
		return s, nil
	}
	locs := ansiEscapeRegexp.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	m := &OffsetMap{}
	prev := 0
	for _, loc := range locs {
		b.WriteString(s[prev:loc[0]])
		m.add(b.Len(), 0, loc[0], loc[1]-loc[0])
		prev = loc[1]
	}
	b.WriteString(s[prev:])
	return b.String(), m
}

// SanitizeUTF8Mapped returns SanitizeUTF8(s) and the map back to s. Like
// strings.ToValidUTF8, every maximal run of invalid bytes becomes one
// U+FFFD.
func SanitizeUTF8Mapped(s string) (string, *OffsetMap) {
	if utf8.ValidString(s) {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	m := &OffsetMap{}
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			b.WriteByte(s[i])
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if r != utf8.RuneError || w != 1 {
			b.WriteString(s[i : i+w])
			i += w
			continue
		}
		run := i
		for i < len(s) {
			if s[i] < utf8.RuneSelf {
				break
			}
			if r, w := utf8.DecodeRuneInString(s[i:]); r != utf8.RuneError || w != 1 {
				break
			}
			i++
		}
		m.add(b.Len(), len("\uFFFD"), run, i-run)
		b.WriteString("\uFFFD")
	}
	return b.String(), m
}

// errJSONString reports a malformed JSON string literal. Callers only feed
// literals encoding/json has already accepted, so seeing it means the map
// and the decoder disagree.
var errJSONString = errors.New("malformed JSON string literal")

// DecodeJSONStringMapped decodes the JSON string literal whose content
// starts at src[start] (the byte after the opening quote) and returns the
// decoded value plus the map from decoded offsets to offsets in src. It
// decodes exactly as encoding/json does: invalid UTF-8 bytes and unpaired
// surrogate escapes become U+FFFD.
func DecodeJSONStringMapped(src string, start int) (string, *OffsetMap, error) {
	var b strings.Builder
	m := &OffsetMap{base: start}
	for i := start; i < len(src); {
		c := src[i]
		switch {
		case c == '"':
			return b.String(), m, nil
		case c == '\\':
			if i+1 >= len(src) {
				return "", nil, errJSONString
			}
			var out byte
			switch src[i+1] {
			case '"', '\\', '/':
				out = src[i+1]
			case 'b':
				out = '\b'
			case 'f':
				out = '\f'
			case 'n':
				out = '\n'
			case 'r':
				out = '\r'
			case 't':
				out = '\t'
			case 'u':
				r := hex4(src, i+2)
				if r < 0 {
					return "", nil, errJSONString
				}
				srcLen := 6
				if utf16.IsSurrogate(r) {
					r2 := rune(-1)
					if i+7 < len(src) && src[i+6] == '\\' && src[i+7] == 'u' {
						r2 = hex4(src, i+8)
					}
					if dec := utf16.DecodeRune(r, r2); dec != unicode.ReplacementChar {
						r, srcLen = dec, 12
					} else {
						r = unicode.ReplacementChar
					}
				}
				d := b.Len()
				b.WriteRune(r)
				m.add(d, b.Len()-d, i, srcLen)
				i += srcLen
				continue
			default:
				return "", nil, errJSONString
			}
			m.add(b.Len(), 1, i, 2)
			b.WriteByte(out)
			i += 2
		case c < 0x20:
			return "", nil, errJSONString
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			i++
		default:
			r, w := utf8.DecodeRuneInString(src[i:])
			if r == utf8.RuneError && w == 1 {
				m.add(b.Len(), len("\uFFFD"), i, 1)
				b.WriteString("\uFFFD")
			} else {
				b.WriteString(src[i : i+w])
			}
			i += w
		}
	}
	return "", nil, errJSONString
}

// hex4 parses the four hex digits at s[i:i+4], or returns -1.
func hex4(s string, i int) rune {
	if i+4 > len(s) {
		return -1
	}
	var r rune
	for _, c := range []byte(s[i : i+4]) {
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c = c - 'a' + 10
		case 'A' <= c && c <= 'F':
			c = c - 'A' + 10
		default:
			return -1
		}
		r = r*16 + rune(c)
	}
	return r
}

// lowerMapped returns strings.ToLower(s) and the map back to s. The map is
// nil (identity) unless some rune lower-cases to a different UTF-8 length.
func lowerMapped(s string) (string, *OffsetMap) {
	if !hasLowerCaseLengthShift(s) {
		return strings.ToLower(s), nil
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	m := &OffsetMap{}
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		d := b.Len()
		b.WriteRune(unicode.ToLower(r))
		if n := b.Len() - d; n != w {
			m.add(d, n, i, w)
		}
		i += w
	}
	return b.String(), m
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
