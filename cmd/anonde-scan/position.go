package main

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// utf8BOM does not count as a column on line 1; editors do not show it.
const utf8BOM = "\uFEFF"

// lineIndex maps byte offsets to 1-based line and column numbers. Columns count
// code points (SARIF "unicodeCodePoints"); invalid UTF-8 bytes count as one.
//
// It caches the last position so ascending queries stay linear on one huge
// line. Out-of-order queries are correct but slower. Not safe for concurrent use.
type lineIndex struct {
	text   string
	starts []int // byte offset of the first character of each line
	bom    bool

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
	// Reuse the cursor only when it is earlier on the same line and not inside the BOM.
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

// endPosition returns SARIF-style end coordinates for a span ending (exclusive)
// at end: the last character's line, one column past it.
func (li *lineIndex) endPosition(end int) (line, col int) {
	_, size := utf8.DecodeLastRuneInString(li.text[:end])
	line, col = li.position(end - size)
	return line, col + 1
}
