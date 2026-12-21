package config_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/config"
)

func names(reg *analyzer.RecognizerRegistry) []string {
	var out []string
	for _, r := range reg.All() {
		out = append(out, r.Name())
	}
	sort.Strings(out)
	return out
}

func parse(t *testing.T, src string) *config.RecognizerConfig {
	t.Helper()
	cfg, err := config.ParseRecognizers("test.yaml", []byte(src))
	if err != nil {
		t.Fatalf("ParseRecognizers: %v", err)
	}
	return cfg
}

func entityFindings(t *testing.T, engine *analyzer.AnalyzerEngine, text, lang, entity string) []string {
	t.Helper()
	res, err := engine.Analyze(context.Background(), text, analyzer.AnalysisConfig{
		Language:        lang,
		ScoreThreshold:  0.3,
		RemoveConflicts: true,
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	var out []string
	for _, r := range res {
		if r.EntityType == entity {
			out = append(out, text[r.Start:r.End])
		}
	}
	return out
}

const engineConfig = `version: 1
recognizers:
  - name: EmployeeIDRecognizer
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
  - name: GermanCaseNumber
    supported_entity: CASE_NUMBER
    supported_language: de
    patterns:
      - name: case number
        regex: '\bAZ \d{3}/\d{2}\b'
        score: 0.9
  - name: WeakTicket
    supported_entity: TICKET
    supported_language: en
    patterns:
      - name: ticket
        regex: '\bT\d{5}\b'
        score: 0.1
    context: [ticket]
disable:
  - EmailRecognizer
`

// TestApply_DefaultEngine: a custom recognizer fires through the full
// engine pipeline and a disabled built-in is silent.
func TestApply_DefaultEngine(t *testing.T) {
	text := "Badge EMP-123456 belongs to alice@example.com."

	baseline := anonde.DefaultAnalyzerEngine()
	if got := entityFindings(t, baseline, text, "en", "EMAIL_ADDRESS"); len(got) != 1 {
		t.Fatalf("baseline EMAIL_ADDRESS findings = %q, want 1 (test would be vacuous)", got)
	}
	if got := entityFindings(t, baseline, text, "en", "EMPLOYEE_ID"); len(got) != 0 {
		t.Fatalf("baseline EMPLOYEE_ID findings = %q, want none", got)
	}

	engine := anonde.DefaultAnalyzerEngine()
	before := len(engine.Registry.All())
	if err := parse(t, engineConfig).Apply(engine.Registry); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got, want := len(engine.Registry.All()), before-1+3; got != want {
		t.Fatalf("registry has %d recognizers, want %d", got, want)
	}
	if got := entityFindings(t, engine, text, "en", "EMPLOYEE_ID"); !reflect.DeepEqual(got, []string{"EMP-123456"}) {
		t.Fatalf("EMPLOYEE_ID findings = %q", got)
	}
	if got := entityFindings(t, engine, text, "en", "EMAIL_ADDRESS"); len(got) != 0 {
		t.Fatalf("EMAIL_ADDRESS findings after disable = %q, want none", got)
	}
}

// TestApply_LanguageAndContext: supported_language limits where a custom
// recognizer runs, and its context words lift a low score over the
// request threshold.
func TestApply_LanguageAndContext(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	if err := parse(t, engineConfig).Apply(engine.Registry); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	de := "Verfahren AZ 123/24 beim Landgericht."
	if got := entityFindings(t, engine, de, "de", "CASE_NUMBER"); !reflect.DeepEqual(got, []string{"AZ 123/24"}) {
		t.Fatalf("de CASE_NUMBER findings = %q", got)
	}
	if got := entityFindings(t, engine, de, "en", "CASE_NUMBER"); len(got) != 0 {
		t.Fatalf("a de-only recognizer ran for an en request: %q", got)
	}

	if got := entityFindings(t, engine, "Reference T12345 is closed.", "en", "TICKET"); len(got) != 0 {
		t.Fatalf("score 0.1 without context passed threshold 0.3: %q", got)
	}
	if got := entityFindings(t, engine, "Your ticket T12345 is closed.", "en", "TICKET"); !reflect.DeepEqual(got, []string{"T12345"}) {
		t.Fatalf("context did not boost the custom score: %q", got)
	}
}

// TestApply_DisableNERDoesNotSkipCustom: disable_ner skips model-backed
// recognizers only; a custom pattern recognizer keeps running.
func TestApply_DisableNERDoesNotSkipCustom(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	if err := parse(t, engineConfig).Apply(engine.Registry); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	res, err := engine.Analyze(context.Background(), "EMP-123456", analyzer.AnalysisConfig{
		Language: "en", ScoreThreshold: 0.3, RemoveConflicts: true, DisableNER: true,
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if len(res) != 1 || res[0].EntityType != "EMPLOYEE_ID" {
		t.Fatalf("findings with disable_ner = %+v", res)
	}
}

// fakeNER stands in for the GLiNER backends' recognizer: its name is the
// one the gliner / gliner-flat pools register.
type fakeNER struct{ name string }

func (f fakeNER) Name() string                 { return f.name }
func (f fakeNER) SupportedEntities() []string  { return []string{"PERSON"} }
func (f fakeNER) SupportedLanguages() []string { return []string{"*"} }
func (f fakeNER) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}

// TestApply_NERShapedRegistry: the gliner backends build the same
// registry plus one NER recognizer. Custom recognizers apply there too,
// and the NER recognizer itself cannot be disabled.
func TestApply_NERShapedRegistry(t *testing.T) {
	for _, nerName := range []string{"GLiNERRecognizer", "GLiNERFlatNERRecognizer", "GLiNERPool", "GLiNERFlatPool"} {
		t.Run(nerName, func(t *testing.T) {
			engine := anonde.DefaultAnalyzerEngine()
			engine.Registry.Add(fakeNER{nerName})
			if err := parse(t, engineConfig).Apply(engine.Registry); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if got := entityFindings(t, engine, "EMP-123456", "en", "EMPLOYEE_ID"); len(got) != 1 {
				t.Fatalf("EMPLOYEE_ID findings = %q", got)
			}
			if !analyzer.HasNERRecognizer(engine) {
				t.Fatal("the NER recognizer is gone after Apply")
			}

			engine = anonde.DefaultAnalyzerEngine()
			engine.Registry.Add(fakeNER{nerName})
			err := parse(t, "version: 1\ndisable: ["+nerName+"]\n").Apply(engine.Registry)
			if err == nil || !strings.Contains(err.Error(), "ANALYZER_BACKEND=patterns") {
				t.Fatalf("disabling %s: err = %v, want a pointer at ANALYZER_BACKEND=patterns", nerName, err)
			}
		})
	}
}

func TestApply_Rejects(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want []string
	}{
		{"unknown disable name", "version: 1\ndisable:\n  - NoSuchRecognizer\n", 3,
			[]string{`no built-in recognizer is named "NoSuchRecognizer"`, "the recognizers this server runs are: ", "EmailRecognizer"}},
		{"wrong case", "version: 1\ndisable: [emailrecognizer]\n", 2, []string{`did you mean "EmailRecognizer"?`}},
		{"missing suffix", "version: 1\ndisable: [Email]\n", 2, []string{`did you mean "EmailRecognizer"?`}},
		{"NER name on a patterns engine", "version: 1\ndisable: [GLiNERPool]\n", 2, []string{"ANALYZER_BACKEND=patterns"}},
		{"custom name is a built-in", `version: 1
recognizers:
  - name: EmailRecognizer
    supported_entity: EMAIL_ADDRESS
    supported_language: "*"
    patterns: [{name: p, regex: 'x@y', score: 0.5}]
`, 3, []string{`"EmailRecognizer" is the name of a built-in recognizer`}},
		{"custom name is a disabled built-in", `version: 1
recognizers:
  - name: EmailRecognizer
    supported_entity: EMAIL_ADDRESS
    supported_language: "*"
    patterns: [{name: p, regex: 'x@y', score: 0.5}]
disable: [EmailRecognizer]
`, 3, []string{"list it under disable and give yours a new name"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := anonde.DefaultAnalyzerEngine()
			before := names(engine.Registry)
			err := parse(t, tc.src).Apply(engine.Registry)
			if err == nil {
				t.Fatal("Apply accepted the config")
			}
			var ce *config.Error
			if !errors.As(err, &ce) {
				t.Fatalf("error is %T, want *config.Error: %v", err, err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("error lacks %q:\n%v", w, err)
				}
			}
			if ce.Issues[0].Line != tc.line {
				t.Fatalf("first issue at line %d, want %d:\n%v", ce.Issues[0].Line, tc.line, err)
			}
			// All or nothing: a rejected config leaves the registry as it was.
			if after := names(engine.Registry); !reflect.DeepEqual(after, before) {
				t.Fatalf("registry changed on error:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

// TestApply_PartiallyValidChangesNothing: one bad disable entry blocks
// the valid parts of the file too.
func TestApply_PartiallyValidChangesNothing(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	before := names(engine.Registry)
	src := strings.Replace(engineConfig, "  - EmailRecognizer\n", "  - EmailRecognizer\n  - NoSuchRecognizer\n", 1)
	if err := parse(t, src).Apply(engine.Registry); err == nil {
		t.Fatal("Apply accepted the config")
	}
	if after := names(engine.Registry); !reflect.DeepEqual(after, before) {
		t.Fatalf("registry changed on error:\nbefore %v\nafter  %v", before, after)
	}
}

func TestApply_NilRegistry(t *testing.T) {
	if err := parse(t, "version: 1\n").Apply(nil); err == nil {
		t.Fatal("Apply(nil) returned nil")
	}
}

// TestExamples: every shipped example file loads and applies to the
// default engine, so docs/CONFIG.md and examples/config never drift from
// the loader.
func TestExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "examples", "config", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no example files under examples/config")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			cfg, err := config.LoadRecognizers(f)
			if err != nil {
				t.Fatalf("LoadRecognizers: %v", err)
			}
			if err := cfg.Apply(anonde.DefaultAnalyzerEngine().Registry); err != nil {
				t.Fatalf("Apply: %v", err)
			}
		})
	}
}

// TestDocsExample: the YAML block in docs/CONFIG.md marked as the full
// example is valid.
func TestDocsExample(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "docs", "CONFIG.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	blocks := 0
	for {
		i := strings.Index(doc, "```yaml\n")
		if i < 0 {
			break
		}
		doc = doc[i+len("```yaml\n"):]
		j := strings.Index(doc, "```")
		if j < 0 {
			t.Fatal("unterminated yaml block in docs/CONFIG.md")
		}
		block := doc[:j]
		doc = doc[j+3:]
		if !strings.HasPrefix(block, "version: 1\n") {
			continue // fragments and counter-examples
		}
		blocks++
		cfg, err := config.ParseRecognizers("docs/CONFIG.md", []byte(block))
		if err != nil {
			t.Fatalf("docs example does not parse: %v\n%s", err, block)
		}
		if err := cfg.Apply(anonde.DefaultAnalyzerEngine().Registry); err != nil {
			t.Fatalf("docs example does not apply: %v\n%s", err, block)
		}
	}
	if blocks == 0 {
		t.Fatal("docs/CONFIG.md has no complete yaml example (a block starting with \"version: 1\")")
	}
}

// TestExample_DenyTermInsideURL: the example deny list scores 0.6, the
// URL recognizer's score, so a codename inside a URL leaves the whole URL
// redacted instead of evicting the URL finding (docs/CONFIG.md,
// "Overlapping findings"). A standalone codename is still found.
func TestExample_DenyTermInsideURL(t *testing.T) {
	cfg, err := config.LoadRecognizers(filepath.Join("..", "examples", "config", "recognizers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	engine := anonde.DefaultAnalyzerEngine()
	if err := cfg.Apply(engine.Registry); err != nil {
		t.Fatal(err)
	}
	const url = "https://bluebird.example.org/patients/4711"
	if got := entityFindings(t, engine, "Open "+url+" now.", "en", "URL"); !reflect.DeepEqual(got, []string{url}) {
		t.Fatalf("URL findings = %q, want the whole URL", got)
	}
	if got := entityFindings(t, engine, "Bluebird ships today.", "en", "PROJECT_CODENAME"); !reflect.DeepEqual(got, []string{"Bluebird"}) {
		t.Fatalf("PROJECT_CODENAME findings = %q", got)
	}
}
