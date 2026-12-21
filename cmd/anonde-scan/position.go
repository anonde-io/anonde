package main

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// utf8BOM is the UTF-8 byte order mark. Editors do not show it, so it does
// not count as a column on line 1.
const utf8BOM = "\uFEFF"

// lineIndex maps byte offsets in a text to 1-based line and column numbers.
// Lines end at "\n" ("\r\n" works the same, the "\r" is the last character
// of its line). Columns count Unicode code points, which is SARIF's
// "unicodeCodePoints" column kind and what editors show; invalid UTF-8
// bytes count as one column each.
//
// A lineIndex remembers the last position it computed. Queries in
// ascending offset order (findings sorted by start, each start followed by
// its end) then count each line's runes once in total instead of once per
// finding, so a minified file with one very long line stays linear.
// Out-of-order queries are still correct, just slower. Not safe for
// concurrent use; each file gets its own.
type lineIndex struct {
	text   string
	starts []int // byte offset of the first character of each line
	bom    bool

	// Cursor: the last offset computed, its 0-based line and its column.
	curOff, curLine, curCol int
	curValid                bool
}

func newLineIndex(text string) *lineIndex {
	starts := []int{0}
	for off := 0; ; {
		i := strings.IndexByte(text[off:], '\n')
		if i < 0 {
			break
		}
		off += i + 1
		starts = append(starts, off)
	}
	return &lineIndex{text: text, starts: starts, bom: strings.HasPrefix(text, utf8BOM)}
}

// position returns the line and column of the character at byte offset off.
func (li *lineIndex) position(off int) (line, col int) {
	i := sort.Search(len(li.starts), func(i int) bool { return li.starts[i] > off }) - 1
	// The cursor is reusable when it sits earlier on the same line, and not
	// inside a BOM (whose column the BOM rule below would discount).
	if li.curValid && li.curLine == i && li.curOff <= off && !(i == 0 && li.bom && li.curOff < len(utf8BOM)) {
		col = li.curCol + utf8.RuneCountInString(li.text[li.curOff:off])
	} else {
		start := li.starts[i]
		if i == 0 && li.bom && off >= len(utf8BOM) {
			start = len(utf8BOM)
		}
		col = utf8.RuneCountInString(li.text[start:off]) + 1
	}
	li.curOff, li.curLine, li.curCol, li.curValid = off, i, col, true
	return i + 1, col
}

// endPosition returns SARIF-style end coordinates for a span ending
// (exclusive) at byte offset end: the line of the span's last character,
// and the column one past it. A span that ends with a newline therefore
// ends on the newline's line, not at column 1 of the next line.
func (li *lineIndex) endPosition(end int) (line, col int) {
	_, size := utf8.DecodeLastRuneInString(li.text[:end])
	line, col = li.position(end - size)
	return line, col + 1
}
