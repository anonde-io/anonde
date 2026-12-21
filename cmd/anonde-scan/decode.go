package main

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// source is the text a file is analyzed as. For UTF-8 input it is the file
// itself. For UTF-16 input (detected by its byte order mark) it is the
// UTF-8 transcoding, with a map back to file byte offsets so reported
// start_byte / end_byte still point into the file.
type source struct {
	text     string
	encoding string // "utf-8", "utf-16le" or "utf-16be"
	// For transcoded input: runeStarts[i] is the UTF-8 offset in text of
	// the i-th rune, fileStarts[i] its byte offset in the file. Both nil
	// for UTF-8 input, where offsets are identical.
	runeStarts []int
	fileStarts []int
	fileLen    int
}

// fileOffset maps a byte offset in s.text to a byte offset in the file.
// Analyzer spans land on rune boundaries of s.text (always valid UTF-8 when
// transcoded); an offset inside a rune maps to the next rune's start.
func (s source) fileOffset(off int) int {
	if s.runeStarts == nil {
		return off
	}
	i := sort.SearchInts(s.runeStarts, off)
	if i >= len(s.runeStarts) {
		return s.fileLen
	}
	return s.fileStarts[i]
}

// decodeSource turns file bytes into a source. It returns ok=false for
// binary content: a NUL byte in the first binarySniffBytes (git's rule),
// unless the file starts with a UTF-16 byte order mark. UTF-16 text is
// full of NUL bytes, so without this check it would be skipped as binary.
// UTF-32 (whose little-endian BOM starts like UTF-16's) and BOM-less
// UTF-16 are not detected and fall through to the binary rule.
func decodeSource(data []byte) (src source, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE, 0x00, 0x00}):
		// UTF-32LE BOM: not supported; the NUL rule decides.
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return decodeUTF16(data, false), true
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return decodeUTF16(data, true), true
	}
	if isBinary(data) {
		return source{}, false
	}
	return source{text: string(data), encoding: "utf-8", fileLen: len(data)}, true
}

// decodeUTF16 transcodes UTF-16 (BOM included, so it stays at offset 0 and
// the column rule for a leading BOM applies) to UTF-8. Unpaired surrogates
// and a trailing odd byte become U+FFFD, so every input byte is covered by
// some rune and no content is dropped.
func decodeUTF16(data []byte, bigEndian bool) source {
	unit := func(i int) uint16 {
		if bigEndian {
			return uint16(data[i])<<8 | uint16(data[i+1])
		}
		return uint16(data[i+1])<<8 | uint16(data[i])
	}
	var b strings.Builder
	b.Grow(len(data))
	n := len(data) / 2
	runeStarts := make([]int, 0, n+1)
	fileStarts := make([]int, 0, n+1)
	for i := 0; i < len(data); {
		runeStarts = append(runeStarts, b.Len())
		fileStarts = append(fileStarts, i)
		if i+1 >= len(data) { // trailing odd byte
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		u := unit(i)
		r := rune(u)
		size := 2
		if utf16.IsSurrogate(r) {
			r = utf8.RuneError
			if u < 0xDC00 && i+3 < len(data) { // high surrogate: try to pair
				if dec := utf16.DecodeRune(rune(u), rune(unit(i+2))); dec != utf8.RuneError {
					r, size = dec, 4
				}
			}
		}
		b.WriteRune(r)
		i += size
	}
	enc := "utf-16le"
	if bigEndian {
		enc = "utf-16be"
	}
	return source{text: b.String(), encoding: enc, runeStarts: runeStarts, fileStarts: fileStarts, fileLen: len(data)}
}

// isBinary applies git's rule: a NUL byte in the first binarySniffBytes.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binarySniffBytes)], 0) >= 0
}

// isBinaryHead is isBinary for the head of a file too large to read whole:
// a UTF-16 BOM means text, as in decodeSource.
func isBinaryHead(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xFF, 0xFE, 0x00, 0x00}) {
		return isBinary(head)
	}
	if bytes.HasPrefix(head, []byte{0xFF, 0xFE}) || bytes.HasPrefix(head, []byte{0xFE, 0xFF}) {
		return false
	}
	return isBinary(head)
}
