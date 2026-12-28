package main

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// source is the text a file is analyzed as: the file itself for UTF-8 (each
// invalid byte replaced, see sanitizeUTF8), or the UTF-8 transcoding of a
// BOM-marked UTF-16 file.
type source struct {
	text     string
	raw      string // UTF-8 input only: the file, for printed values
	encoding string // "utf-8", "utf-16le" or "utf-16be"
	// Transcoded input only: rune i starts at runeStarts[i] in text and
	// fileStarts[i] in the file, so reported byte offsets point into the file.
	runeStarts []int
	fileStarts []int
	fileLen    int
}

// fileOffset maps a byte offset in s.text to one in the file. An offset inside
// a rune maps to the next rune's start.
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

// decodeSource returns ok=false for binary content (see isBinary). A UTF-16 BOM
// is checked first because UTF-16 text is full of NUL bytes. UTF-32 and
// BOM-less UTF-16 are not detected.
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
	return source{text: sanitizeUTF8(data), raw: string(data), encoding: "utf-8", fileLen: len(data)}, true
}

// value returns text[start:end] as it is in the file.
func (s source) value(start, end int) string {
	if s.raw != "" {
		return s.raw[start:end]
	}
	return s.text[start:end]
}

// sanitizeUTF8 replaces each byte of invalid UTF-8 with '?', keeping every
// offset. The engine lower-cases text to match context words, which turns an
// invalid byte into the 3-byte U+FFFD and shifts every window after it.
func sanitizeUTF8(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	b := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			b = append(b, '?')
		} else {
			b = append(b, data[i:i+size]...)
		}
		i += size
	}
	return string(b)
}

// decodeUTF16 transcodes UTF-16 to UTF-8, keeping the BOM. Unpaired surrogates
// and a trailing odd byte become U+FFFD so no input byte is dropped.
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
		if i+1 >= len(data) {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		u := unit(i)
		r := rune(u)
		size := 2
		if utf16.IsSurrogate(r) {
			r = utf8.RuneError
			if u < 0xDC00 && i+3 < len(data) {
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

// isBinaryHead is isBinary for the head of a file too large to read whole.
func isBinaryHead(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xFF, 0xFE, 0x00, 0x00}) {
		return isBinary(head)
	}
	if bytes.HasPrefix(head, []byte{0xFF, 0xFE}) || bytes.HasPrefix(head, []byte{0xFE, 0xFF}) {
		return false
	}
	return isBinary(head)
}
