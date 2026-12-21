package main

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// TestNoFindingWithoutLetterOrDigit: in this log PhoneRecognizer matches
// across the line break ("112\n2026") and loses to the IP address and the
// timestamp on both sides. Its leftover, the "\n", must not be reported as
// a finding of its own.
func TestNoFindingWithoutLetterOrDigit(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "app.log")
	writeFile(t, f, "user=robert ip=240.252.157.112\n2026-02-23T12:32:55Z WARN password.reset\n")
	code, stdout, stderr := runCLI(t, "", "--format", "json", "--show-values", f)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d\n%s", code, exitFindings, stderr)
	}
	r := decodeJSON(t, stdout)
	if len(r.Findings) == 0 {
		t.Fatal("no findings; the input no longer exercises the resolver")
	}
	for _, fd := range r.Findings {
		if fd.Value == nil || !strings.ContainsFunc(*fd.Value, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
			t.Errorf("finding %+v holds no letter or digit", fd)
		}
	}
}
