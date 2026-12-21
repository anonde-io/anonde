package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/config"
	"github.com/anonde-io/anonde/internal/api"
	"github.com/anonde-io/anonde/internal/core"
	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/policy"
	"github.com/anonde-io/anonde/internal/store"
)

const bootConfig = `version: 1
recognizers:
  - name: EmployeeIDRecognizer
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
  - name: WeakTicket
    supported_entity: TICKET
    supported_language: en
    patterns:
      - name: ticket
        regex: '\bT\d{5}\b'
        score: 0.1
disable:
  - EmailRecognizer
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recognizers.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// anonymize composes the HTTP surface the way main() does and returns the
// response of one POST /v1/anonymizations.
func anonymize(t *testing.T, engine *analyzer.AnalyzerEngine, content string) map[string]any {
	t.Helper()
	svc := core.NewService(engine, anonde.DefaultAnonymizerEngine(),
		store.NewMemoryVault(), store.NewMemoryStore(), &policy.Static{}, metrics.NewNoop())
	httpAPI := api.NewHTTPServer(svc)
	ts := httptest.NewServer(newConcurrencyLimiter(0).wrap(httpAPI.Routes()))
	defer ts.Close()

	body, _ := json.Marshal(map[string]any{"tenant_id": "demo", "content": content, "options": map[string]any{"language": "en"}})
	resp, err := http.Post(ts.URL+"/v1/anonymizations", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/anonymizations: %s", resp.Status)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRecognizersConfig_Boot runs the boot step main() runs, then the
// native REST API: the custom recognizer's entity is tokenized and the
// disabled built-in's entity is not.
func TestRecognizersConfig_Boot(t *testing.T) {
	const text = "Badge EMP-123456 belongs to alice@example.com."

	baseline := anonymize(t, anonde.DefaultAnalyzerEngine(), text)["anonymized_content"].(string)
	if !strings.Contains(baseline, "<EMAIL_ADDRESS_") || strings.Contains(baseline, "<EMPLOYEE_ID_") {
		t.Fatalf("baseline anonymized_content = %q; want an email token and no employee token", baseline)
	}

	t.Setenv(config.RecognizersConfigEnv, writeConfig(t, bootConfig))
	engine := anonde.DefaultAnalyzerEngine()
	applyRecognizersConfigFromEnv(engine)

	got := anonymize(t, engine, text)["anonymized_content"].(string)
	if !strings.Contains(got, "<EMPLOYEE_ID_DEMO_") || strings.Contains(got, "EMP-123456") {
		t.Fatalf("anonymized_content = %q; want EMP-123456 replaced by an EMPLOYEE_ID token", got)
	}
	if strings.Contains(got, "<EMAIL_ADDRESS_") {
		t.Fatalf("anonymized_content = %q; EmailRecognizer is disabled but an email token was minted", got)
	}
}

func TestRecognizersConfig_UnsetIsNoop(t *testing.T) {
	t.Setenv(config.RecognizersConfigEnv, "  ")
	engine := anonde.DefaultAnalyzerEngine()
	before := len(engine.Registry.All())
	applyRecognizersConfigFromEnv(engine)
	if after := len(engine.Registry.All()); after != before {
		t.Fatalf("registry changed from %d to %d with the variable blank", before, after)
	}
}

// TestRecognizersConfig_LogLines: the boot log says what was applied and
// warns about a score the default threshold drops, and never prints a
// regex or deny-list term.
func TestRecognizersConfig_LogLines(t *testing.T) {
	path := writeConfig(t, bootConfig)
	lines, err := applyRecognizersConfig(anonde.DefaultAnalyzerEngine(), path)
	if err != nil {
		t.Fatalf("applyRecognizersConfig: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d log lines, want 2:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	want := "recognizers config " + path + ": added 2 custom recognizer(s) [EmployeeIDRecognizer WeakTicket], disabled 1 built-in(s) [EmailRecognizer]"
	if lines[0] != want {
		t.Fatalf("summary line =\n%s\nwant\n%s", lines[0], want)
	}
	if !strings.Contains(lines[1], "WARNING: "+path+":10:") || !strings.Contains(lines[1], `"WeakTicket"`) {
		t.Fatalf("warning line = %s", lines[1])
	}
	for _, l := range lines {
		if strings.Contains(l, `\d`) {
			t.Fatalf("log line prints a regex: %s", l)
		}
	}
}

// TestRecognizersConfig_InvalidExits: an invalid file stops the process
// with a non-zero status and file:line positions on stderr. Runs the boot
// step in a child process, since it calls log.Fatalf.
func TestRecognizersConfig_InvalidExits(t *testing.T) {
	if os.Getenv("ANONDE_TEST_BOOT_CHILD") == "1" {
		applyRecognizersConfigFromEnv(anonde.DefaultAnalyzerEngine())
		return // reached only when the config was accepted
	}
	cases := map[string]struct {
		content string
		want    []string
	}{
		"unknown key":      {"version: 1\nrecognisers: []\n", []string{":2: unknown key \"recognisers\""}},
		"bad score":        {strings.Replace(bootConfig, "score: 0.9", "score: 9", 1), []string{":9:16: recognizers[0].patterns[0].score: 9 is out of range"}},
		"unknown disable":  {"version: 1\ndisable: [NoSuchRecognizer]\n", []string{":2:11: disable[0]: no built-in recognizer is named \"NoSuchRecognizer\""}},
		"missing file":     {"", []string{"no such file or directory"}},
		"invalid regex":    {strings.Replace(bootConfig, `'\bEMP-\d{6}\b'`, `'(?<=x)EMP'`, 1), []string{":8:16: recognizers[0].patterns[0].regex: invalid regex"}},
		"name of built-in": {strings.Replace(bootConfig, "name: WeakTicket", "name: PhoneRecognizer", 1), []string{":10:11: recognizers[1].name: \"PhoneRecognizer\" is the name of a built-in recognizer"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "missing.yaml")
			if tc.content != "" {
				path = writeConfig(t, tc.content)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestRecognizersConfig_InvalidExits$")
			cmd.Env = append(os.Environ(), "ANONDE_TEST_BOOT_CHILD=1", config.RecognizersConfigEnv+"="+path)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			ee, ok := err.(*exec.ExitError)
			if !ok || ee.ExitCode() == 0 {
				t.Fatalf("child exited with %v, want a non-zero exit; stderr:\n%s", err, stderr.String())
			}
			out := stderr.String()
			if !strings.Contains(out, config.RecognizersConfigEnv+": ") {
				t.Fatalf("stderr does not name %s:\n%s", config.RecognizersConfigEnv, out)
			}
			for _, w := range tc.want {
				if strings.HasPrefix(w, ":") {
					w = path + w // a file:line position
				}
				if !strings.Contains(out, w) {
					t.Fatalf("stderr lacks %q:\n%s", w, out)
				}
			}
		})
	}
}
