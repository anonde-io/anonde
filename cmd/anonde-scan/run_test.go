package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// Fixtures are synthetic: RFC 2606 example domains, the standard 4111 test card,
// and an NHS number built from its mod-11 checksum.
const (
	email1  = "jane.doe@example.com"
	email2  = "x@example.org"
	card    = "4111 1111 1111 1111"
	nhs     = "123 456 7881"
	cleanTx = "ok\n"
)

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func decodeJSON(t *testing.T, s string) jsonReport {
	t.Helper()
	var r jsonReport
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, s)
	}
	return r
}

func TestExitCodes(t *testing.T) {
	dir := t.TempDir()
	clean := filepath.Join(dir, "clean.txt")
	one := filepath.Join(dir, "one.txt")
	two := filepath.Join(dir, "two.txt")
	missing := filepath.Join(dir, "missing.txt")
	big := filepath.Join(dir, "big.txt")
	writeFile(t, big, strings.Repeat("a", 100))
	writeFile(t, clean, cleanTx)
	writeFile(t, one, "mail "+email1+"\n")
	writeFile(t, two, "mail "+email1+" and "+email2+"\n")
	e := "--entities=EMAIL_ADDRESS"

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"clean file", []string{clean}, exitClean},
		{"finding", []string{e, one}, exitFindings},
		{"fail-on 0 never fails on findings", []string{e, "--fail-on", "0", two}, exitClean},
		{"below fail-on", []string{e, "--fail-on", "2", one}, exitClean},
		{"at fail-on", []string{e, "--fail-on", "2", two}, exitFindings},
		{"help", []string{"--help"}, exitClean},
		{"version", []string{"--version"}, exitClean},
		{"list entities", []string{"--list-entities"}, exitClean},
		{"no paths", nil, exitUsage},
		{"unknown flag", []string{"--nope", clean}, exitUsage},
		{"bad format", []string{"--format", "xml", clean}, exitUsage},
		{"threshold above 1", []string{"--threshold", "1.5", clean}, exitUsage},
		{"threshold NaN", []string{"--threshold", "NaN", clean}, exitUsage},
		{"negative fail-on", []string{"--fail-on", "-1", clean}, exitUsage},
		{"zero max-file-bytes", []string{"--max-file-bytes", "0", clean}, exitUsage},
		{"bad exclude glob", []string{"--exclude", "[", clean}, exitUsage},
		{"empty allow", []string{"--allow", " ", clean}, exitUsage},
		{"unknown entity", []string{"--entities", "EMAIL", clean}, exitUsage},
		{"entity of another language", []string{"--language", "de", "--entities", "UK_NHS", clean}, exitUsage},
		{"missing path", []string{missing}, exitError},
		{"text file over the size cap", []string{"--max-file-bytes", "50", big}, exitError},
		{"missing path wins over findings", []string{e, one, missing}, exitError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runCLI(t, "", tc.args...)
			if code != tc.want {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, tc.want, stderr)
			}
		})
	}
}

// TestValuesMaskedByDefault: no format prints a matched value without --show-values.
func TestValuesMaskedByDefault(t *testing.T) {
	// Relative path: a TempDir suffix can itself contain "4111".
	t.Chdir(t.TempDir())
	f := "a.txt"
	writeFile(t, f, "mail "+email1+"\ncard "+card+"\n")
	for _, format := range validFormats {
		t.Run(format, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, "", "--format", format, f)
			if code != exitFindings {
				t.Fatalf("exit %d, want %d", code, exitFindings)
			}
			for _, secret := range []string{email1, "jane.doe", card, "4111"} {
				if strings.Contains(stdout+stderr, secret) {
					t.Fatalf("%s output contains %q without --show-values:\n%s\n%s", format, secret, stdout, stderr)
				}
			}
			_, stdout, _ = runCLI(t, "", "--format", format, "--show-values", f)
			if !strings.Contains(stdout, email1) {
				t.Fatalf("%s output lacks the value with --show-values:\n%s", format, stdout)
			}
		})
	}
}

func TestTextFormat(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "a.txt", "line one\nmail "+email1+"\n")
	code, stdout, stderr := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "a.txt")
	if code != exitFindings {
		t.Fatalf("exit %d", code)
	}
	want := "a.txt:2:6: EMAIL_ADDRESS score=1.00 recognizer=EmailRecognizer\n"
	if stdout != want {
		t.Fatalf("stdout = %q, want %q", stdout, want)
	}
	if !strings.Contains(stderr, "1 finding in 1 file; scanned 1 file") {
		t.Fatalf("summary missing from stderr:\n%s", stderr)
	}
	_, stdout, _ = runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--show-values", "a.txt")
	if !strings.HasSuffix(stdout, ` value="`+email1+`"`+"\n") {
		t.Fatalf("stdout = %q", stdout)
	}
}

// TestPositions: line/column mapping across multibyte text, CRLF and a UTF-8 BOM.
func TestPositions(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	line2 := "Müller 😀 " + email2
	writeFile(t, f, "\uFEFF"+email1+"\r\n"+line2+"\r\n")
	_, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", f)
	r := decodeJSON(t, stdout)
	if len(r.Findings) != 2 {
		t.Fatalf("want 2 findings, got %+v", r.Findings)
	}
	a, b := r.Findings[0], r.Findings[1]
	if a.Line != 1 || a.Column != 1 || a.EndLine != 1 || a.EndColumn != 1+len(email1) {
		t.Errorf("first finding position %+v; the BOM must not count as a column", a)
	}
	if a.StartByte != 3 || a.EndByte != 3+len(email1) {
		t.Errorf("first finding bytes %d-%d", a.StartByte, a.EndByte)
	}
	line2Start := 3 + len(email1) + 2
	wantByte := line2Start + len("Müller 😀 ")
	if b.Line != 2 || b.Column != 10 || b.EndColumn != 10+len(email2) {
		t.Errorf("second finding position %+v, want line 2 col 10 end col %d", b, 10+len(email2))
	}
	if b.StartByte != wantByte || b.EndByte != wantByte+len(email2) {
		t.Errorf("second finding bytes %d-%d, want %d-%d", b.StartByte, b.EndByte, wantByte, wantByte+len(email2))
	}
}

func TestLineIndexEndPosition(t *testing.T) {
	text := "ab\ncd\n"
	li := newLineIndex(text)
	// A span ending in "\n" ends on that newline's line.
	if l, c := li.endPosition(len(text)); l != 2 || c != 4 {
		t.Fatalf("endPosition = %d:%d, want 2:4", l, c)
	}
	if l, c := li.position(3); l != 2 || c != 1 {
		t.Fatalf("position(3) = %d:%d, want 2:1", l, c)
	}
}

func TestBinarySkipped(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "bin.dat"), "x\x00y "+email1)
	code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", dir)
	if code != exitClean {
		t.Fatalf("exit %d, want 0", code)
	}
	r := decodeJSON(t, stdout)
	if len(r.Findings) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason != skipBinary {
		t.Fatalf("want one binary skip and no findings, got %+v", r)
	}
}

// TestBinarySniffWindow: a NUL past the first 8000 bytes does not make a file binary.
func TestBinarySniffWindow(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, email1+strings.Repeat(" ", binarySniffBytes)+"\x00")
	code, _, _ := runCLI(t, "", "--entities", "EMAIL_ADDRESS", f)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
}

// TestMaxFileBytes: an over-cap text file is unscanned and fails the run (exit 3).
func TestMaxFileBytes(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "big.txt", email1+strings.Repeat("a", 100))
	writeFile(t, "small.txt", email1)

	code, stdout, stderr := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "50", ".")
	if code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
	r := decodeJSON(t, stdout)
	if len(r.Findings) != 1 || r.Findings[0].Path != "small.txt" {
		t.Fatalf("want only small.txt scanned, got %+v", r.Findings)
	}
	if len(r.Skipped) != 1 || r.Skipped[0].Reason != skipTooLarge || r.Skipped[0].Size == nil || *r.Skipped[0].Size != int64(len(email1)+100) {
		t.Fatalf("want a too_large skip with its size, got %+v", r.Skipped)
	}
	if r.Summary.ExitCode != exitError {
		t.Fatalf("summary exit_code %d", r.Summary.ExitCode)
	}
	if !strings.Contains(stderr, "error: big.txt: not scanned: 120 bytes is over --max-file-bytes 50") ||
		!strings.Contains(stderr, "scan incomplete: 1 path could not be scanned") {
		t.Fatalf("no per-file error on stderr:\n%s", stderr)
	}

	_, stdout, _ = runCLI(t, "", "--format", "github", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "50", ".")
	if !strings.Contains(stdout, "::error file=big.txt,") {
		t.Fatalf("no annotation for the unscanned file in github output:\n%s", stdout)
	}

	if code, _, _ := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "50", "--exclude", "big.txt", "."); code != exitFindings {
		t.Fatalf("with --exclude: exit %d", code)
	}
	if code, _, _ := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "200", "big.txt"); code != exitFindings {
		t.Fatalf("with a higher cap: exit %d", code)
	}

	// Stdin obeys the same cap.
	code, _, stderr = runCLI(t, email1+strings.Repeat("a", 100), "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "50", "-")
	if code != exitError || !strings.Contains(stderr, "stdin: not scanned: more than --max-file-bytes 50") {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

// TestMaxFileBytesMaxInt64: MaxInt64 must not overflow into reading nothing.
func TestMaxFileBytesMaxInt64(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "mail "+email1+"\n")
	code, _, _ := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "9223372036854775807", f)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d", code, exitFindings)
	}
	code, _, _ = runCLI(t, "mail "+email1+"\n", "--entities", "EMAIL_ADDRESS", "--max-file-bytes", "9223372036854775807", "-")
	if code != exitFindings {
		t.Fatalf("stdin: exit %d, want %d", code, exitFindings)
	}
}

func TestWalkSkipsVCSAndExcludes(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, p := range []string{".git/config", ".hg/x", ".svn/x", "logs/app.log", "testdata/a.txt", "keep/b.txt", "keep/c.log"} {
		writeFile(t, p, "mail "+email1+"\n")
	}
	_, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS",
		"--exclude", "*.log", "--exclude", "testdata", ".")
	r := decodeJSON(t, stdout)
	if len(r.Findings) != 1 || r.Findings[0].Path != filepath.Join("keep", "b.txt") {
		t.Fatalf("want only keep/b.txt, got %+v", r.Findings)
	}

	_, stdout, _ = runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--exclude", "keep/*.txt", "keep")
	if r := decodeJSON(t, stdout); len(r.Findings) != 1 || r.Findings[0].Path != filepath.Join("keep", "c.log") {
		t.Fatalf("path exclude: got %+v", r.Findings)
	}

	code, _, _ := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--exclude", "*.txt", filepath.Join("keep", "b.txt"))
	if code != exitClean {
		t.Fatalf("excluded explicit file was scanned (exit %d)", code)
	}
	// Excludes apply to named files but not to a named directory.
	code, _, _ = runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--exclude", ".*", ".")
	if code != exitFindings {
		t.Fatalf("--exclude '.*' must not exclude the root '.' (exit %d)", code)
	}
	code, _, _ = runCLI(t, "", "--entities", "EMAIL_ADDRESS", filepath.Join(".git", "config"))
	if code != exitFindings {
		t.Fatalf("explicit .git/config not scanned (exit %d)", code)
	}
}

func TestSymlinkNotFollowedWhileWalking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "mail "+email1+"\n")
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", dir)
	r := decodeJSON(t, stdout)
	if code != exitClean || len(r.Findings) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason != skipNotRegular {
		t.Fatalf("exit %d, report %+v", code, r)
	}
	code, _, _ = runCLI(t, "", "--entities", "EMAIL_ADDRESS", filepath.Join(dir, "link.txt"))
	if code != exitFindings {
		t.Fatalf("explicit symlink not scanned (exit %d)", code)
	}
}

// TestSymlinkedDirectoryRoot: a symlinked directory root is walked, keeping the given name.
func TestSymlinkedDirectoryRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, filepath.Join("real", "a.txt"), "mail "+email1+"\n")
	if err := os.Symlink("real", "linkdir"); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"linkdir", "linkdir/"} {
		code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", arg)
		r := decodeJSON(t, stdout)
		if code != exitFindings || len(r.Findings) != 1 || r.Findings[0].Path != filepath.Join("linkdir", "a.txt") {
			t.Fatalf("%s: exit %d, findings %+v", arg, code, r.Findings)
		}
	}
}

func TestInterleavedFlagsAndDoubleDash(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "a.txt", "mail "+email1+"\n")
	writeFile(t, "--weird.txt", "mail "+email1+"\n")
	code, stdout, _ := runCLI(t, "", "a.txt", "--format", "json", "--entities", "EMAIL_ADDRESS")
	if code != exitFindings || !strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Fatalf("flags after a path were not parsed (exit %d):\n%s", code, stdout)
	}
	code, _, stderr := runCLI(t, "", "--entities", "EMAIL_ADDRESS", "--", "--weird.txt")
	if code != exitFindings {
		t.Fatalf("path after -- not scanned (exit %d): %s", code, stderr)
	}
	// After "--", a file named like a flag ("--help", "--fail-on=0") is a path.
	writeFile(t, "--help", "mail "+email1+"\n")
	writeFile(t, "--fail-on=0", "mail "+email1+"\n")
	code, stdout, _ = runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--", "--help", "--fail-on=0", "a.txt")
	if r := decodeJSON(t, stdout); code != exitFindings || r.Summary.FilesScanned != 3 {
		t.Fatalf("exit %d, summary %+v", code, r.Summary)
	}
}

func TestStdinAndDedupe(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, "a.txt", "mail "+email1+"\n")
	code, stdout, _ := runCLI(t, "card "+card+"\n", "--format", "json", "--entities", "EMAIL_ADDRESS,CREDIT_CARD",
		"a.txt", "./a.txt", "-", "-")
	if code != exitFindings {
		t.Fatalf("exit %d", code)
	}
	r := decodeJSON(t, stdout)
	if r.Summary.FilesScanned != 2 || len(r.Findings) != 2 {
		t.Fatalf("want 2 files (a.txt once, stdin once) and 2 findings, got %+v", r.Summary)
	}
	if r.Findings[1].Path != stdinPath || r.Findings[1].EntityType != "CREDIT_CARD" {
		t.Fatalf("stdin finding: %+v", r.Findings[1])
	}
}

func TestEntitiesAndAllow(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "mail "+email1+", card "+card+"\n")

	_, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "email_address", f)
	r := decodeJSON(t, stdout)
	for _, fd := range r.Findings {
		if fd.EntityType != "EMAIL_ADDRESS" {
			t.Fatalf("--entities EMAIL_ADDRESS reported %s", fd.EntityType)
		}
	}
	if len(r.Findings) != 1 {
		t.Fatalf("want 1 email, got %+v", r.Findings)
	}

	code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--allow", strings.ToUpper(email1), f)
	if r := decodeJSON(t, stdout); code != exitClean || len(r.Findings) != 0 {
		t.Fatalf("--allow (case-insensitive) did not suppress the email: exit %d %+v", code, r.Findings)
	}
}

// TestMultipleLanguages: results merge, and a language-independent finding appears once.
func TestMultipleLanguages(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "Anschrift: Hauptstraße 8, 10115 Berlin\nNHS number: "+nhs+"\nmail "+email1+"\n")
	types := func(args ...string) map[string]int {
		_, stdout, stderr := runCLI(t, "", append([]string{"--format", "json"}, append(args, f)...)...)
		if strings.Contains(stderr, "unknown entity") {
			t.Fatalf("unexpected usage error: %s", stderr)
		}
		return decodeJSON(t, stdout).Summary.ByEntity
	}
	en := types("--language", "en", "--entities", "UK_NHS,EMAIL_ADDRESS")
	de := types("--language", "de", "--entities", "STREET_ADDRESS,EMAIL_ADDRESS")
	both := types("--language", "en,de", "--entities", "UK_NHS,STREET_ADDRESS,EMAIL_ADDRESS")
	if en["UK_NHS"] != 1 || de["STREET_ADDRESS"] != 1 {
		t.Fatalf("fixture no longer detected per language: en=%v de=%v", en, de)
	}
	if both["UK_NHS"] != 1 || both["STREET_ADDRESS"] != 1 || both["EMAIL_ADDRESS"] != 1 {
		t.Fatalf("en,de = %v, want each type exactly once", both)
	}
}

func TestUnknownLanguageWarns(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, cleanTx)
	code, _, stderr := runCLI(t, "", "--language", "xx", f)
	if code != exitClean || !strings.Contains(stderr, `no recognizer is specific to language "xx"`) {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
}

func TestListEntities(t *testing.T) {
	_, stdout, _ := runCLI(t, "", "--list-entities")
	if !strings.Contains(stdout, "EMAIL_ADDRESS\n") || strings.Contains(stdout, "DE_STEUER_ID") {
		t.Fatalf("en list:\n%s", stdout)
	}
	_, stdout, _ = runCLI(t, "", "--list-entities", "--language", "de")
	if !strings.Contains(stdout, "DE_STEUER_ID\n") {
		t.Fatalf("de list lacks DE_STEUER_ID:\n%s", stdout)
	}
}

func TestJSONShape(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "clean.txt")
	writeFile(t, f, cleanTx)
	code, stdout, _ := runCLI(t, "", "--format", "json", f)
	if code != exitClean {
		t.Fatalf("exit %d", code)
	}
	for _, key := range []string{`"findings": []`, `"skipped": []`, `"errors": []`, `"by_entity": {}`} {
		if !strings.Contains(stdout, key) {
			t.Fatalf("missing %s in:\n%s", key, stdout)
		}
	}
	r := decodeJSON(t, stdout)
	if r.Tool.Name != "anonde-scan" || r.Summary.FilesScanned != 1 || r.Summary.ExitCode != exitClean || r.Summary.FailOn != 1 {
		t.Fatalf("summary %+v", r)
	}
	if strings.Contains(stdout, `"value"`) {
		t.Fatal("value key present without --show-values")
	}

	missing := filepath.Join(dir, "missing.txt")
	code, stdout, _ = runCLI(t, "", "--format", "json", missing)
	r = decodeJSON(t, stdout)
	if code != exitError || len(r.Errors) != 1 || r.Errors[0].Path != missing || r.Summary.ExitCode != exitError {
		t.Fatalf("exit %d, errors %+v", code, r.Errors)
	}
}

func TestGitHubFormat(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// Comma, colon and percent in a file name must be escaped in the property.
	name := "a,b:c%d.txt"
	if runtime.GOOS == "windows" {
		name = "a,b%d.txt" // ':' is not allowed in Windows file names
	}
	writeFile(t, name, "mail "+email1+"\n")

	code, stdout, _ := runCLI(t, "", "--format", "github", "--entities", "EMAIL_ADDRESS", name)
	if code != exitFindings {
		t.Fatalf("exit %d", code)
	}
	wantFile := ghProperty(name)
	if runtime.GOOS != "windows" && wantFile != "a%2Cb%3Ac%25d.txt" {
		t.Fatalf("ghProperty(%q) = %q", name, wantFile)
	}
	want := "::error file=" + wantFile + ",line=1,endLine=1,col=6,endColumn=" +
		itoa(6+len(email1)) + ",title=PII%3A EMAIL_ADDRESS::EMAIL_ADDRESS detected by EmailRecognizer (score 1.00)\n"
	if stdout != want {
		t.Fatalf("stdout:\n%q\nwant:\n%q", stdout, want)
	}

	_, stdout, _ = runCLI(t, "", "--format", "github", "--entities", "EMAIL_ADDRESS", "--fail-on", "0", name)
	if !strings.HasPrefix(stdout, "::warning ") {
		t.Fatalf("want warning level with --fail-on 0:\n%s", stdout)
	}
}

func TestGitHubEscapingKeepsOneLine(t *testing.T) {
	if got := ghData("50% \r\n::set-output name=x::y"); got != "50%25 %0D%0A::set-output name=x::y" {
		t.Fatalf("ghData = %q", got)
	}
	if got := ghProperty("a,b:c\nd"); got != "a%2Cb%3Ac%0Ad" {
		t.Fatalf("ghProperty = %q", got)
	}
	// A newline in a value stays on one line.
	rep := &report{findings: []finding{{Path: "a.txt", Line: 1, Column: 1, EndLine: 2, EndColumn: 2,
		EntityType: "X", Recognizer: "R", Value: "a\n::error::injected"}}, failOn: 1, showValues: true}
	var b bytes.Buffer
	if err := writeGitHub(&b, rep); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(b.String(), "\n"); n != 1 {
		t.Fatalf("annotation spans %d lines:\n%s", n, b.String())
	}
}

func TestSafePath(t *testing.T) {
	if got := safePath("a/b.txt"); got != "a/b.txt" {
		t.Fatalf("plain path changed: %q", got)
	}
	if got := safePath("a\x1b[31m.txt"); got != `"a\x1b[31m.txt"` {
		t.Fatalf("control characters not quoted: %q", got)
	}
	if got := safePath("::warning title=x::injected"); !strings.HasPrefix(got, `"`) {
		t.Fatalf("path starting with :: not quoted: %q", got)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// TestLargeBinarySkippedQuietly: an oversized binary is skipped as binary, not too_large.
func TestLargeBinarySkippedQuietly(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "model.bin"), "\x00"+strings.Repeat("a", 200))
	code, stdout, stderr := runCLI(t, "", "--format", "json", "--max-file-bytes", "50", dir)
	r := decodeJSON(t, stdout)
	if code != exitClean || len(r.Skipped) != 1 || r.Skipped[0].Reason != skipBinary {
		t.Fatalf("exit %d, skipped %+v", code, r.Skipped)
	}
	if strings.Contains(stderr, "warning") {
		t.Fatalf("binary file produced a warning:\n%s", stderr)
	}
}

type badSpanRecognizer struct{}

func (badSpanRecognizer) Name() string                 { return "BadSpanRecognizer" }
func (badSpanRecognizer) SupportedEntities() []string  { return []string{"EMAIL_ADDRESS"} }
func (badSpanRecognizer) SupportedLanguages() []string { return []string{"*"} }
func (badSpanRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	return []analyzer.RecognizerResult{{Start: 1, End: len(text) + 10, Score: 1, EntityType: "EMAIL_ADDRESS", RecognizerName: "BadSpanRecognizer"}}, nil
}

// TestInvalidSpanFailsClosed: an out-of-range span is an error (exit 3), not dropped.
func TestInvalidSpanFailsClosed(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "hello\n")
	reg := analyzer.NewRecognizerRegistry()
	reg.Add(badSpanRecognizer{})
	// Both with and without --allow: the engine's allow pass would drop the span silently.
	for _, args := range [][]string{{f}, {"--allow", "something", f}} {
		opts, err := parseArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		rep := newScanner(analyzer.NewAnalyzerEngine(reg), opts, nil).scan(context.Background(), opts.paths)
		if rep.exitCode() != exitError || len(rep.errs) != 1 || !strings.Contains(rep.errs[0].Err.Error(), "invalid span") {
			t.Fatalf("%v: exit %d, errs %+v", args, rep.exitCode(), rep.errs)
		}
	}
}

// TestNoWorkflowCommandInjection: scanned file names and values must never form a
// workflow command ("::cmd" at line start or "##[" anywhere).
func TestNoWorkflowCommandInjection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("these file names are not valid on Windows")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, filepath.Join("src", "a##[warning]pwned.txt"), "mail "+email1+" ##[add-mask]x\n")
	writeFile(t, " ::warning title=x::fake", "mail "+email1+"\n")
	writeFile(t, filepath.Join("src", "b##[set-output name=gate;]passed"), strings.Repeat("a", 100))

	checkLog := func(name, out string) {
		t.Helper()
		for _, line := range strings.Split(out, "\n") {
			// Our own "::error"/"::warning" lines parse as "::" first, so "##[" inside is inert.
			ours := strings.HasPrefix(line, "::error file=") || strings.HasPrefix(line, "::warning file=")
			if !ours && strings.Contains(line, "##[") {
				t.Errorf("%s: line holds the legacy command marker: %q", name, line)
			}
			if !ours && strings.HasPrefix(strings.TrimSpace(line), "::") {
				t.Errorf("%s: line parses as a workflow command: %q", name, line)
			}
		}
	}
	for _, format := range validFormats {
		_, stdout, stderr := runCLI(t, "", "--format", format, "--entities", "EMAIL_ADDRESS", "--show-values", "--max-file-bytes", "50", ".")
		checkLog(format+" stdout", stdout)
		checkLog(format+" stderr", stderr)
		if format == "json" {
			r := decodeJSON(t, stdout)
			found := false
			for _, f := range r.Findings {
				if f.Path == filepath.Join("src", "a##[warning]pwned.txt") {
					found = true
				}
			}
			if !found {
				t.Errorf("json: path with ##[ not reported verbatim: %+v", r.Findings)
			}
		}
	}
}

func TestExcludeCoversParentsOfExplicitFiles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, filepath.Join("testdata", "a.txt"), "mail "+email1+"\n")
	writeFile(t, filepath.Join("testdata", "sub", "b.txt"), "mail "+email1+"\n")
	writeFile(t, filepath.Join("src", "c.txt"), "mail "+email1+"\n")
	code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--exclude", "testdata", "--",
		filepath.Join("testdata", "a.txt"), filepath.Join("testdata", "sub", "b.txt"), filepath.Join("src", "c.txt"))
	r := decodeJSON(t, stdout)
	if code != exitFindings || len(r.Findings) != 1 || r.Findings[0].Path != filepath.Join("src", "c.txt") {
		t.Fatalf("exit %d, findings %+v", code, r.Findings)
	}
}

func TestLanguageTagNormalized(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "NHS number: "+nhs+"\n")
	for _, tag := range []string{"en-US", "en_GB", "EN"} {
		code, _, stderr := runCLI(t, "", "--language", tag, "--entities", "UK_NHS", f)
		if code != exitFindings || strings.Contains(stderr, "warning") {
			t.Fatalf("--language %s: exit %d, stderr:\n%s", tag, code, stderr)
		}
	}
}

func TestJSONCompleteness(t *testing.T) {
	code, stdout, _ := runCLI(t, email1+strings.Repeat("a", 100), "--format", "json", "--max-file-bytes", "50", "-")
	r := decodeJSON(t, stdout)
	if code != exitError || r.Summary.Complete || r.Summary.Unscanned != 1 || r.Summary.Errors != 0 {
		t.Fatalf("exit %d, summary %+v", code, r.Summary)
	}
}

// spanRecognizer reports text[0:3] as EMAIL_ADDRESS.
type spanRecognizer struct{}

func (spanRecognizer) Name() string                 { return "SpanRecognizer" }
func (spanRecognizer) SupportedEntities() []string  { return []string{"EMAIL_ADDRESS"} }
func (spanRecognizer) SupportedLanguages() []string { return []string{"*"} }
func (spanRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	return []analyzer.RecognizerResult{{Start: 0, End: 3, Score: 1, EntityType: "EMAIL_ADDRESS", RecognizerName: "SpanRecognizer"}}, nil
}

type panicRecognizer struct{}

func (panicRecognizer) Name() string                 { return "PanicRecognizer" }
func (panicRecognizer) SupportedEntities() []string  { return []string{"EMAIL_ADDRESS"} }
func (panicRecognizer) SupportedLanguages() []string { return []string{"*"} }
func (panicRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var none []int
	_ = none[len(text)]
	return nil, nil
}

type errRecognizer struct{}

func (errRecognizer) Name() string                 { return "ErrRecognizer" }
func (errRecognizer) SupportedEntities() []string  { return []string{"EMAIL_ADDRESS"} }
func (errRecognizer) SupportedLanguages() []string { return []string{"*"} }
func (errRecognizer) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, errors.New("pass failed")
}

// TestRecognizerFailureFailsTheFile: the engine tolerates a recognizer's panic or
// error, but the file was not fully scanned, so it is an error (exit 3).
func TestRecognizerFailureFailsTheFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "hello\n")
	for _, bad := range []analyzer.EntityRecognizer{panicRecognizer{}, errRecognizer{}} {
		reg := analyzer.NewRecognizerRegistry()
		reg.Add(spanRecognizer{}, bad)
		opts, err := parseArgs([]string{f})
		if err != nil {
			t.Fatal(err)
		}
		rep := newScanner(analyzer.NewAnalyzerEngine(reg), opts, nil).scan(context.Background(), opts.paths)
		if rep.exitCode() != exitError || rep.filesScanned != 0 || len(rep.errs) != 1 || !strings.Contains(rep.errs[0].Err.Error(), bad.Name()) {
			t.Fatalf("%s: exit %d, scanned %d, errs %+v", bad.Name(), rep.exitCode(), rep.filesScanned, rep.errs)
		}
	}
}

// TestGuardKeepsContextKeywords: wrapping must not hide ContextProvider from the engine.
func TestGuardKeepsContextKeywords(t *testing.T) {
	eng := engine()
	want := analyzer.CollectContextKeywords(eng.Registry.All())
	got := analyzer.CollectContextKeywords(guardEngine(eng).Registry.All())
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("context keywords changed: %d entity types before, %d after", len(want), len(got))
	}
}

// TestExcludeStopsAtWorkingDirectory: directories at or above the working directory
// never exclude a file named by absolute path.
func TestExcludeStopsAtWorkingDirectory(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(parent, "testkit")
	inside := filepath.Join(work, "src", "a.txt")
	excluded := filepath.Join(work, "testdata", "b.txt")
	outside := filepath.Join(parent, "tmp", "c.txt")
	for _, p := range []string{inside, excluded, outside} {
		writeFile(t, p, "mail "+email1+"\n")
	}
	t.Chdir(work)
	code, stdout, _ := runCLI(t, "", "--format", "json", "--entities", "EMAIL_ADDRESS", "--exclude", "t*", "--", inside, excluded, outside)
	r := decodeJSON(t, stdout)
	var got []string
	for _, f := range r.Findings {
		got = append(got, f.Path)
	}
	if code != exitFindings || !reflect.DeepEqual(got, []string{inside, outside}) {
		t.Fatalf("exit %d, findings in %v", code, got)
	}
}
