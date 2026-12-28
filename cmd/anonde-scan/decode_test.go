package main

import (
	"context"
	"encoding/binary"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// utf16Bytes encodes s as UTF-16 with a BOM, as PowerShell 5.1 and Excel write files.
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

// TestUTF16Scanned: BOM-marked UTF-16 is scanned, not skipped as binary.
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
		if fd.Line != 2 || fd.Column != 10 || fd.EndColumn != 10+len(email1) {
			t.Fatalf("bigEndian=%v: position %+v", be, fd)
		}
		// File offset in units: BOM 1 + "name,mail\r\n" 11 + "Müller " 7 + emoji 2 + "," 1.
		wantStart := 2 * 22
		if fd.StartByte != wantStart || fd.EndByte != wantStart+2*len(email1) {
			t.Fatalf("bigEndian=%v: bytes %d-%d, want %d-%d", be, fd.StartByte, fd.EndByte, wantStart, wantStart+2*len(email1))
		}
	}
}

func TestDecodeUTF16Malformed(t *testing.T) {
	// BOM, "a", lone high surrogate, "b", lone low surrogate, trailing odd byte.
	data := []byte{0xFF, 0xFE, 'a', 0, 0x00, 0xD8, 'b', 0, 0x00, 0xDC, 'c'}
	src, ok := decodeSource(data)
	if !ok || src.encoding != "utf-16le" {
		t.Fatalf("ok=%v encoding=%q", ok, src.encoding)
	}
	want := "\uFEFFa\uFFFDb\uFFFD\uFFFD"
	if src.text != want {
		t.Fatalf("text %q, want %q", src.text, want)
	}
	if got := src.fileStarts[len(src.fileStarts)-1]; got != len(data)-1 {
		t.Fatalf("last rune file offset %d, want %d", got, len(data)-1)
	}
	if got := src.fileOffset(len(src.text)); got != len(data) {
		t.Fatalf("end offset maps to %d, want %d", got, len(data))
	}
	if got := src.fileOffset(7); got != 6 {
		t.Fatalf("fileOffset(7) = %d, want 6", got)
	}
}

func TestDecodeSourceBinaryRules(t *testing.T) {
	if _, ok := decodeSource([]byte("plain\x00text")); ok {
		t.Fatal("NUL without a UTF-16 BOM must be binary")
	}
	// UTF-32LE starts like UTF-16LE but is not decoded.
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

func naivePosition(text string, off int) (int, int) {
	lineStart := strings.LastIndexByte(text[:off], '\n') + 1
	line := strings.Count(text[:off], "\n") + 1
	if line == 1 && strings.HasPrefix(text, utf8BOM) && off >= len(utf8BOM) {
		lineStart = len(utf8BOM)
	}
	return line, utf8.RuneCountInString(text[lineStart:off]) + 1
}

// TestLineIndexCursor: the cursor agrees with counting from the line start.
func TestLineIndexCursor(t *testing.T) {
	text := utf8BOM + "aé😀b\nxyz\r\n\nü long line with ünïcödé 😀 text\nlast"
	var offs []int
	for i := range text {
		offs = append(offs, i)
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

// BenchmarkLongLine: one 2 MB line with many findings; position mapping must stay linear.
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

// TestInvalidUTF8KeepsContext: a Windows-1252 file must find what its UTF-8
// form finds; the engine lower-cases invalid bytes to 3-byte U+FFFD, which
// shifted every context window after them.
func TestInvalidUTF8KeepsContext(t *testing.T) {
	const tail = "Checking account 123456789012 for payroll.\n"
	cp1252 := strings.Repeat("\x93ok\x94 ", 30) + "\n" + tail
	dir := t.TempDir()
	f := filepath.Join(dir, "note.txt")
	writeFile(t, f, cp1252)
	code, stdout, _ := runCLI(t, "", "--format", "json", "--show-values", "--entities", "US_BANK_NUMBER", f)
	r := decodeJSON(t, stdout)
	at := strings.Index(cp1252, "123456789012")
	if code != exitFindings || len(r.Findings) != 1 || r.Findings[0].StartByte != at || *r.Findings[0].Value != "123456789012" {
		t.Fatalf("exit %d, findings %+v", code, r.Findings)
	}
}

// TestInvalidUTF8ValueFromFile: values are printed from the file's bytes, not
// from the text the engine saw.
func TestInvalidUTF8ValueFromFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "\xe4bc def\n")
	reg := analyzer.NewRecognizerRegistry()
	reg.Add(spanRecognizer{})
	opts, err := parseArgs([]string{"--show-values", f})
	if err != nil {
		t.Fatal(err)
	}
	rep := newScanner(analyzer.NewAnalyzerEngine(reg), opts, nil).scan(context.Background(), opts.paths)
	if len(rep.findings) != 1 || rep.findings[0].Value != "\xe4bc" || rep.findings[0].EndColumn != 4 {
		t.Fatalf("findings %+v, errs %+v", rep.findings, rep.errs)
	}
}
