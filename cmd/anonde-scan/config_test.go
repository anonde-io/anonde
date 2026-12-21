package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/core"
)

const scanConfig = `version: 1
recognizers:
  - name: EmployeeIDRecognizer
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
disable:
  - EmailRecognizer
`

// TestConfigFlag: --config adds the file's recognizers and disables the
// listed built-ins, for scanning, --entities and --list-entities.
func TestConfigFlag(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "recognizers.yaml")
	writeFile(t, cfg, scanConfig)
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "badge EMP-123456 mail "+email1+"\n")

	code, stdout, stderr := runCLI(t, "", "--format", "json", "--config", cfg, f)
	if code != exitFindings {
		t.Fatalf("exit %d, want %d; stderr:\n%s", code, exitFindings, stderr)
	}
	var sawEmployee bool
	for _, fd := range decodeJSON(t, stdout).Findings {
		if fd.EntityType == "EMAIL_ADDRESS" {
			t.Fatalf("EmailRecognizer is disabled by the config but reported: %+v", fd)
		}
		sawEmployee = sawEmployee || fd.EntityType == "EMPLOYEE_ID"
	}
	if !sawEmployee {
		t.Fatalf("custom recognizer did not fire:\n%s", stdout)
	}

	if code, _, stderr := runCLI(t, "", "--config", cfg, "--entities", "EMPLOYEE_ID", f); code != exitFindings {
		t.Fatalf("--entities EMPLOYEE_ID with --config: exit %d; stderr:\n%s", code, stderr)
	}
	_, stdout, _ = runCLI(t, "", "--config", cfg, "--list-entities")
	if !strings.Contains(stdout, "EMPLOYEE_ID\n") {
		t.Fatalf("--list-entities with --config lacks EMPLOYEE_ID:\n%s", stdout)
	}

	// The process-wide default engine is untouched: without --config the
	// email is found again and the custom type is unknown.
	_, stdout, _ = runCLI(t, "", "--format", "json", f)
	var sawEmail bool
	for _, fd := range decodeJSON(t, stdout).Findings {
		if fd.EntityType == "EMPLOYEE_ID" {
			t.Fatal("a later run without --config still has the custom recognizer")
		}
		sawEmail = sawEmail || fd.EntityType == "EMAIL_ADDRESS"
	}
	if !sawEmail {
		t.Fatal("a later run without --config lost EmailRecognizer")
	}
}

// TestConfigFlag_Invalid: a config that does not load or apply is a usage
// error (exit 2, nothing scanned) whose message carries file:line.
func TestConfigFlag_Invalid(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "mail "+email1+"\n")
	cases := map[string]struct {
		content string // "" = the file does not exist
		want    string // in stderr; a leading ":" means "<path>:"
	}{
		"missing file":      {"", "no such file"},
		"unknown key":       {"version: 1\nrecognisers: []\n", `:2:`},
		"invalid regex":     {strings.Replace(scanConfig, `'\bEMP-\d{6}\b'`, `'(?<=x)EMP'`, 1), ":8:16:"},
		"unknown disable":   {"version: 1\ndisable: [NoSuchRecognizer]\n", `"NoSuchRecognizer"`},
		"name of a builtin": {strings.Replace(scanConfig, "name: EmployeeIDRecognizer", "name: PhoneRecognizer", 1), `"PhoneRecognizer"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := filepath.Join(t.TempDir(), "recognizers.yaml")
			if tc.content != "" {
				writeFile(t, cfg, tc.content)
			}
			code, stdout, stderr := runCLI(t, "", "--config", cfg, f)
			if code != exitUsage {
				t.Fatalf("exit %d, want %d; stderr:\n%s", code, exitUsage, stderr)
			}
			if stdout != "" {
				t.Fatalf("a report was written although nothing was scanned:\n%s", stdout)
			}
			want := tc.want
			if strings.HasPrefix(want, ":") {
				want = cfg + want
			}
			if !strings.Contains(stderr, want) {
				t.Fatalf("stderr lacks %q:\n%s", want, stderr)
			}
		})
	}
	if code, _, _ := runCLI(t, "", "--config", " ", f); code != exitUsage {
		t.Fatalf("empty --config: exit %d, want %d", code, exitUsage)
	}
}

// TestConfigFlag_WarnsBelowThreshold: a custom recognizer that --threshold
// would always drop is reported on stderr, as the server logs it.
func TestConfigFlag_WarnsBelowThreshold(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "recognizers.yaml")
	writeFile(t, cfg, strings.Replace(scanConfig, "score: 0.9", "score: 0.2", 1))
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, cleanTx)
	_, _, stderr := runCLI(t, "", "--config", cfg, f)
	if !strings.Contains(stderr, "warning: "+cfg+":3:") || !strings.Contains(stderr, `"EmployeeIDRecognizer"`) {
		t.Fatalf("no threshold warning:\n%s", stderr)
	}
	if _, _, stderr := runCLI(t, "", "--config", cfg, "--threshold", "0.1", f); strings.Contains(stderr, "warning") {
		t.Fatalf("warning although --threshold keeps the findings:\n%s", stderr)
	}
}

// TestDefaultThresholdMatchesServer: the CLI's default is the server's.
func TestDefaultThresholdMatchesServer(t *testing.T) {
	if defaultThreshold != core.DefaultScoreThreshold {
		t.Fatalf("defaultThreshold %v != core.DefaultScoreThreshold %v", defaultThreshold, core.DefaultScoreThreshold)
	}
}

// textProbe records the text every Analyze call receives.
type textProbe struct {
	mu    sync.Mutex
	texts []string
}

func (p *textProbe) Name() string                 { return "TextProbe" }
func (p *textProbe) SupportedEntities() []string  { return []string{"PROBE"} }
func (p *textProbe) SupportedLanguages() []string { return []string{"*"} }
func (p *textProbe) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	p.mu.Lock()
	p.texts = append(p.texts, text)
	p.mu.Unlock()
	return nil, nil
}

// TestBOMStrippedBeforeAnalyze: the analyzer never sees a leading byte
// order mark (UTF-8, or kept by the UTF-16 transcoding), and positions
// and byte offsets still refer to the file.
func TestBOMStrippedBeforeAnalyze(t *testing.T) {
	dir := t.TempDir()
	utf8File := filepath.Join(dir, "utf8.txt")
	writeFile(t, utf8File, "\uFEFFmail "+email1+"\n")
	utf16File := filepath.Join(dir, "utf16.txt")
	writeFile(t, utf16File, string(utf16Bytes("mail "+email1+"\n", false)))

	probe := &textProbe{}
	engine := anonde.DefaultAnalyzerEngine()
	engine.Registry.Add(probe)
	opts, err := parseArgs([]string{utf8File, utf16File})
	if err != nil {
		t.Fatal(err)
	}
	rep := newScanner(engine, opts, nil).scan(context.Background(), opts.paths)

	if len(probe.texts) == 0 {
		t.Fatal("the probe recognizer never ran")
	}
	for _, text := range probe.texts {
		if strings.HasPrefix(text, utf8BOM) {
			t.Fatalf("the analyzer received a leading BOM: %q", text)
		}
	}
	var emails []finding
	for _, fd := range rep.findings {
		if fd.EntityType == "EMAIL_ADDRESS" {
			emails = append(emails, fd)
		}
	}
	if len(emails) != 2 {
		t.Fatalf("want one email per file, got %+v", rep.findings)
	}
	for _, fd := range emails {
		wantStart := len(utf8BOM) + len("mail ") // UTF-8: 3 + 5 bytes
		wantEnd := wantStart + len(email1)
		if fd.Path == utf16File {
			wantStart, wantEnd = 2*(1+len("mail ")), 2*(1+len("mail ")+len(email1))
		}
		if fd.Line != 1 || fd.Column != 6 || fd.StartByte != wantStart || fd.EndByte != wantEnd {
			t.Fatalf("%s: line %d col %d bytes %d-%d, want line 1 col 6 bytes %d-%d",
				fd.Path, fd.Line, fd.Column, fd.StartByte, fd.EndByte, wantStart, wantEnd)
		}
	}
}
