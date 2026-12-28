package textscan

import (
	"unicode"
	"unicode/utf8"
)

// TrimLineBreakEdges narrows [start, end) past edge white space that holds a
// line break: a line break between findings is layout, and covering it would
// make the anonymized text lose the line. Edge white space without a line
// break stays covered. A span outside text is returned unchanged.
func TrimLineBreakEdges(text string, start, end int) (int, int) {
	if start < 0 || end > len(text) || start >= end {
		return start, end
	}
	i, brk := start, false
	for i < end {
		r, n := utf8.DecodeRuneInString(text[i:end])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		i += n
	}
	if brk {
		start = i
	}
	j, brk := end, false
	for j > start {
		r, n := utf8.DecodeLastRuneInString(text[start:j])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		j -= n
	}
	if brk {
		end = j
	}
	return start, end
}

// isLineBreak reports whether r ends a line (LF, CR, VT, FF, NEL, Unicode
// separators).
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}
