package main

import (
	"encoding/binary"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// utf16Bytes encodes s as UTF-16 with a byte order mark, the way Windows
// PowerShell 5.1 ("Out-File") and Excel "Unicode Text" write files.
func utf16Bytes(s string, bigEndian bool) []byte {
	units := utf16.Encode([]rune("\uFEFF" + s))
	out := make([]byte, 2*len(units))
	for i, u := range units {
		if bigEndian {
			binary.BigEndian.PutUint16(out[2*i:], u)
		} else {
			binary.LittleEndian.PutUint16(out[2*i:], u)
		}
	}
	return out
}

// TestUTF16Scanned: UTF-16 text with a BOM is decoded and scanned instead
// of being skipped as binary. Lines and columns refer to characters;
// start_byte / end_byte point into the UTF-16 file.
func TestUTF16Scanned(t *testing.T) {
	for _, be := range []bool{false, true} {
		dir := t.TempDir()
		f := filepath.Join(dir, "export.csv")
		content := "name,mail\r\nMüller 😀," + email1 + "\r\n"
		writeFile(t, f, string(utf16Bytes(content, be)))

		code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", f)
		if code != exitFindings {
			t.Fatalf("bigEndian=%v: exit %d:\n%s", be, code, stdout)
		}
		r := decodeJSON(t, stdout)
		if len(r.Findings) != 1 || len(r.Skipped) != 0 {
			t.Fatalf("bigEndian=%v: report %+v", be, r)
		}
		fd := r.Findings[0]
		// Line 2 is "Müller 😀,jane...": the email starts at code point 10.
		if fd.Line != 2 || fd.Column != 10 || fd.EndColumn != 10+len(email1) {
			t.Fatalf("bigEndian=%v: position %+v", be, fd)
		}
		// File offset: BOM (1 unit) + "name,mail\r\n" (11) + "Müller " (7)
		// + the emoji (2 units, a surrogate pair) + "," (1) = 22 units.
		wantStart := 2 * 22
		if fd.StartByte != wantStart || fd.EndByte != wantStart+2*len(email1) {
			t.Fatalf("bigEndian=%v: bytes %d-%d, want %d-%d", be, fd.StartByte, fd.EndByte, wantStart, wantStart+2*len(email1))
		}
	}
}

func TestDecodeUTF16Malformed(t *testing.T) {
	// BOM, "a", an unpaired high surrogate, "b", an unpaired low
	// surrogate, then a trailing odd byte.
	data := []byte{0xFF, 0xFE, 'a', 0, 0x00, 0xD8, 'b', 0, 0x00, 0xDC, 'c'}
	src, ok := decodeSource(data)
	if !ok || src.encoding != "utf-16le" {
		t.Fatalf("ok=%v encoding=%q", ok, src.encoding)
	}
	want := "\uFEFFa\uFFFDb\uFFFD\uFFFD"
	if src.text != want {
		t.Fatalf("text %q, want %q", src.text, want)
	}
	// Every input byte is covered: the last rune starts at the odd byte.
	if got := src.fileStarts[len(src.fileStarts)-1]; got != len(data)-1 {
		t.Fatalf("last rune file offset %d, want %d", got, len(data)-1)
	}
	if got := src.fileOffset(len(src.text)); got != len(data) {
		t.Fatalf("end offset maps to %d, want %d", got, len(data))
	}
	// "b" is the 4th rune: UTF-8 offset 3+1+3 = 7, file offset 6.
	if got := src.fileOffset(7); got != 6 {
		t.Fatalf("fileOffset(7) = %d, want 6", got)
	}
}

func TestDecodeSourceBinaryRules(t *testing.T) {
	if _, ok := decodeSource([]byte("plain\x00text")); ok {
		t.Fatal("NUL without a UTF-16 BOM must be binary")
	}
	// The UTF-32LE BOM starts with the UTF-16LE BOM; it is not decoded.
	if _, ok := decodeSource([]byte{0xFF, 0xFE, 0, 0, 'a', 0, 0, 0}); ok {
		t.Fatal("UTF-32LE must fall through to the binary rule")
	}
	if src, ok := decodeSource([]byte("héllo")); !ok || src.encoding != "utf-8" || src.runeStarts != nil {
		t.Fatalf("UTF-8 input: ok=%v %+v", ok, src)
	}
	if isBinaryHead([]byte{0xFE, 0xFF, 0, 'a'}) {
		t.Fatal("a UTF-16BE head must not be binary")
	}
}

// naivePosition is the reference: count from the start of the line.
func naivePosition(text string, off int) (int, int) {
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	line := strings.Count(text[:off], "\n") + 1
	if line == 1 && strings.HasPrefix(text, utf8BOM) && off >= len(utf8BOM) {
		lineStart = len(utf8BOM)
	}
	return line, utf8.RuneCountInString(text[lineStart:off]) + 1
}

// TestLineIndexCursor: the cursor gives the same answers as counting from
// the line start, for ascending and random query orders.
func TestLineIndexCursor(t *testing.T) {
	text := utf8BOM + "aé😀b\nxyz\r\n\nü long line with ünïcödé 😀 text\nlast"
	var offs []int
	for i := range text {
		offs = append(offs, i) // rune starts only, like analyzer spans
	}
	check := func(order []int) {
		li := newLineIndex(text)
		for _, off := range order {
			l, c := li.position(off)
			wl, wc := naivePosition(text, off)
			if l != wl || c != wc {
				t.Fatalf("position(%d) = %d:%d, want %d:%d", off, l, c, wl, wc)
			}
		}
	}
	check(offs)
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		shuffled := append([]int(nil), offs...)
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		check(shuffled)
	}
}

// BenchmarkLongLine: one 2 MB line with many findings, the shape of a
// minified bundle or a single-line JSON export. Position mapping must stay
// linear in the line length, not quadratic.
func BenchmarkLongLine(b *testing.B) {
	var sb strings.Builder
	for sb.Len() < 2<<20 {
		sb.WriteString(`{"mail":"` + email1 + `"},`)
	}
	text := sb.String()
	var offs []int
	for i := 0; ; {
		j := strings.Index(text[i:], email1)
		if j < 0 {
			break
		}
		offs = append(offs, i+j, i+j+len(email1))
		i += j + len(email1)
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		li := newLineIndex(text)
		for k := 0; k < len(offs); k += 2 {
			li.position(offs[k])
			li.endPosition(offs[k+1])
		}
	}
}
