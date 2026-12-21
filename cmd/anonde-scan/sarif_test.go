package main

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sarifDoc is a loose view of the SARIF output, decoded independently of
// the writer's own types so the test checks the JSON, not the structs.
type sarifDoc struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []struct {
		ColumnKind string `json:"columnKind"`
		Tool       struct {
			Driver struct {
				Name  string `json:"name"`
				Rules []struct {
					ID               string            `json:"id"`
					ShortDescription map[string]string `json:"shortDescription"`
					FullDescription  map[string]string `json:"fullDescription"`
					Help             map[string]string `json:"help"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Invocations []struct {
			ExecutionSuccessful        bool `json:"executionSuccessful"`
			ExitCode                   int  `json:"exitCode"`
			ToolExecutionNotifications []struct {
				Level   string            `json:"level"`
				Message map[string]string `json:"message"`
			} `json:"toolExecutionNotifications"`
		} `json:"invocations"`
		Results []struct {
			RuleID    string            `json:"ruleId"`
			RuleIndex int               `json:"ruleIndex"`
			Level     string            `json:"level"`
			Message   map[string]string `json:"message"`
			Locations []struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI string `json:"uri"`
					} `json:"artifactLocation"`
					Region struct {
						StartLine   int `json:"startLine"`
						StartColumn int `json:"startColumn"`
						EndLine     int `json:"endLine"`
						EndColumn   int `json:"endColumn"`
					} `json:"region"`
				} `json:"physicalLocation"`
			} `json:"locations"`
		} `json:"results"`
	} `json:"runs"`
}

func decodeSARIF(t *testing.T, s string) sarifDoc {
	t.Helper()
	var d sarifDoc
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("SARIF is not JSON: %v\n%s", err, s)
	}
	if len(d.Runs) != 1 {
		t.Fatalf("want 1 run, got %d", len(d.Runs))
	}
	return d
}

func TestSARIF(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFile(t, filepath.Join("my docs", "a.txt"), "mail "+email1+"\ncard "+card+"\n")
	writeFile(t, "big.txt", strings.Repeat("a", 100))

	code, stdout, _ := runCLI(t, "", "--format", "sarif", "--entities", "EMAIL_ADDRESS,CREDIT_CARD", "--max-file-bytes", "80", ".")
	if code != exitError { // big.txt is over the cap: the scan is incomplete
		t.Fatalf("exit %d", code)
	}
	d := decodeSARIF(t, stdout)
	if d.Version != "2.1.0" || d.Schema == "" {
		t.Fatalf("version %q schema %q", d.Version, d.Schema)
	}
	run := d.Runs[0]
	// SARIF 2.1.0 §3.14.27: columnKind is required when there are results.
	if run.ColumnKind != "unicodeCodePoints" {
		t.Fatalf("columnKind = %q", run.ColumnKind)
	}
	if run.Tool.Driver.Name != "anonde-scan" {
		t.Fatalf("driver name %q", run.Tool.Driver.Name)
	}
	// GitHub requires id, shortDescription, fullDescription and help.
	for _, r := range run.Tool.Driver.Rules {
		if r.ID == "" || r.ShortDescription["text"] == "" || r.FullDescription["text"] == "" || r.Help["text"] == "" {
			t.Fatalf("incomplete rule %+v", r)
		}
	}
	if len(run.Results) != 2 {
		t.Fatalf("want 2 results, got %d", len(run.Results))
	}
	for _, res := range run.Results {
		if run.Tool.Driver.Rules[res.RuleIndex].ID != res.RuleID {
			t.Fatalf("ruleIndex %d does not point at %s", res.RuleIndex, res.RuleID)
		}
		if res.Level != "error" {
			t.Fatalf("level %q, want error when the findings fail the run", res.Level)
		}
		loc := res.Locations[0].PhysicalLocation
		// Relative, forward slashes, percent-encoded.
		if loc.ArtifactLocation.URI != "my%20docs/a.txt" {
			t.Fatalf("uri %q", loc.ArtifactLocation.URI)
		}
	}
	email := run.Results[0].Locations[0].PhysicalLocation.Region
	if email.StartLine != 1 || email.StartColumn != 6 || email.EndLine != 1 || email.EndColumn != 6+len(email1) {
		t.Fatalf("email region %+v", email)
	}
	inv := run.Invocations[0]
	if inv.ExecutionSuccessful || inv.ExitCode != exitError {
		t.Fatalf("invocation %+v, want unsuccessful with exit 3", inv)
	}
	if len(inv.ToolExecutionNotifications) != 1 || inv.ToolExecutionNotifications[0].Level != "error" ||
		!strings.Contains(inv.ToolExecutionNotifications[0].Message["text"], "big.txt") {
		t.Fatalf("want one error notification for big.txt, got %+v", inv.ToolExecutionNotifications)
	}
	if strings.Contains(stdout, email1) || strings.Contains(stdout, "4111") {
		t.Fatal("SARIF contains a matched value without --show-values")
	}
}

func TestSARIFWarningLevelAndErrors(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	writeFile(t, f, "mail "+email1+"\n")
	missing := filepath.Join(dir, "missing.txt")

	code, stdout, _ := runCLI(t, "", "--format", "sarif", "--entities", "EMAIL_ADDRESS", "--fail-on", "0", f, missing)
	if code != exitError {
		t.Fatalf("exit %d", code)
	}
	run := decodeSARIF(t, stdout).Runs[0]
	if run.Results[0].Level != "warning" {
		t.Fatalf("level %q, want warning with --fail-on 0", run.Results[0].Level)
	}
	// Absolute paths become file:// URIs.
	if uri := run.Results[0].Locations[0].PhysicalLocation.ArtifactLocation.URI; !strings.HasPrefix(uri, "file:///") {
		t.Fatalf("absolute path uri %q", uri)
	}
	inv := run.Invocations[0]
	if inv.ExecutionSuccessful || inv.ExitCode != exitError {
		t.Fatalf("invocation %+v, want unsuccessful with exit 3", inv)
	}
	if len(inv.ToolExecutionNotifications) != 1 || inv.ToolExecutionNotifications[0].Level != "error" {
		t.Fatalf("notifications %+v", inv.ToolExecutionNotifications)
	}
}

func TestSARIFURI(t *testing.T) {
	cases := map[string]string{
		"a/b.txt":     "a/b.txt",
		"a b/c#d.txt": "a%20b/c%23d.txt",
		"ü.txt":       "%C3%BC.txt",
	}
	if runtime.GOOS != "windows" {
		cases["c:x/y.txt"] = "./c:x/y.txt" // a colon in the first segment is not a scheme
		cases["/abs/a b.txt"] = "file:///abs/a%20b.txt"
	}
	for in, want := range cases {
		if got := sarifURI(filepath.FromSlash(in)); got != want {
			t.Errorf("sarifURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSARIFEmptyRun(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "clean.txt")
	writeFile(t, f, cleanTx)
	_, stdout, _ := runCLI(t, "", "--format", "sarif", f)
	if !strings.Contains(stdout, `"results": []`) || !strings.Contains(stdout, `"rules": []`) {
		t.Fatalf("empty run must have [] results and rules:\n%s", stdout)
	}
}
