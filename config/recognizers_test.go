package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// validFile exercises every key the schema accepts.
const validFile = `version: 1
recognizers:
  - name: EmployeeIDRecognizer
    type: custom
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
      - name: badge
        regex: '\bBDG\d{4}\b'
        score: 0.6
    context: [employee, staff]
  - name: Project codenames
    supported_entity: PROJECT
    supported_languages: [en, de]
    deny_list: [Bluebird, "Nordlicht"]
    deny_list_score: 0.8
disable:
  - UsernameRecognizer
`

func mustParse(t *testing.T, src string) *RecognizerConfig {
	t.Helper()
	cfg, err := ParseRecognizers("test.yaml", []byte(src))
	if err != nil {
		t.Fatalf("ParseRecognizers: %v", err)
	}
	return cfg
}

func TestParseRecognizers_Valid(t *testing.T) {
	cfg := mustParse(t, validFile)

	recs := cfg.Recognizers()
	if len(recs) != 2 {
		t.Fatalf("got %d recognizers, want 2", len(recs))
	}
	emp, proj := recs[0], recs[1]
	if emp.Name() != "EmployeeIDRecognizer" || !reflect.DeepEqual(emp.SupportedEntities(), []string{"EMPLOYEE_ID"}) ||
		!reflect.DeepEqual(emp.SupportedLanguages(), []string{"*"}) {
		t.Fatalf("employee recognizer = %s %v %v", emp.Name(), emp.SupportedEntities(), emp.SupportedLanguages())
	}
	if proj.Name() != "Project codenames" || !reflect.DeepEqual(proj.SupportedLanguages(), []string{"en", "de"}) {
		t.Fatalf("project recognizer = %s %v", proj.Name(), proj.SupportedLanguages())
	}
	cp, ok := emp.(analyzer.ContextProvider)
	if !ok {
		t.Fatal("custom recognizer does not implement analyzer.ContextProvider")
	}
	if got := cp.ContextKeywords(); !reflect.DeepEqual(got, map[string][]string{"EMPLOYEE_ID": {"employee", "staff"}}) {
		t.Fatalf("ContextKeywords = %v", got)
	}
	if got := proj.(analyzer.ContextProvider).ContextKeywords(); got != nil {
		t.Fatalf("ContextKeywords without context = %v, want nil", got)
	}
	if got := cfg.Disabled(); !reflect.DeepEqual(got, []string{"UsernameRecognizer"}) {
		t.Fatalf("Disabled = %v", got)
	}
	if cfg.Source() != "test.yaml" {
		t.Fatalf("Source = %q", cfg.Source())
	}
}

// TestParseRecognizers_EmptyLists: a version-only or empty-list file is valid.
func TestParseRecognizers_EmptyLists(t *testing.T) {
	for _, src := range []string{"version: 1\n", "version: 1\nrecognizers: []\n", "version: 1\nrecognizers: []\ndisable: []\n"} {
		cfg := mustParse(t, src)
		if len(cfg.Recognizers()) != 0 || len(cfg.Disabled()) != 0 {
			t.Fatalf("%q: got %d recognizers, %d disabled", src, len(cfg.Recognizers()), len(cfg.Disabled()))
		}
	}
}

func analyze(t *testing.T, r analyzer.EntityRecognizer, text string) []analyzer.RecognizerResult {
	t.Helper()
	res, err := r.Analyze(context.Background(), text, nil, "en")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	return res
}

func surfaces(text string, res []analyzer.RecognizerResult) []string {
	var out []string
	for _, r := range res {
		out = append(out, text[r.Start:r.End])
	}
	return out
}

func TestCustomRecognizer_Patterns(t *testing.T) {
	emp := mustParse(t, validFile).Recognizers()[0]

	// Offsets are byte offsets, past multibyte text.
	text := "Grüße an Jürgen, Ausweis EMP-123456 und emp-654321, Karte BDG1234."
	res := analyze(t, emp, text)
	got := surfaces(text, res)
	want := []string{"EMP-123456", "emp-654321", "BDG1234"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %q, want %q", got, want)
	}
	for _, r := range res {
		if r.EntityType != "EMPLOYEE_ID" || r.RecognizerName != "EmployeeIDRecognizer" {
			t.Fatalf("finding = %+v", r)
		}
	}
	if res[0].Score != 0.9 || res[2].Score != 0.6 {
		t.Fatalf("scores = %v, %v; want 0.9, 0.6", res[0].Score, res[2].Score)
	}
}

func TestCustomRecognizer_RegexFlags(t *testing.T) {
	src := `version: 1
recognizers:
  - name: CaseSensitive
    supported_entity: CODE
    supported_language: en
    patterns:
      - {name: upper only, regex: '(?-i)\bAB\d{3}\b', score: 0.7}
  - name: Multiline
    supported_entity: LINE_ID
    supported_language: en
    patterns:
      - {name: line start, regex: '^ID \d+$', score: 0.7}
`
	recs := mustParse(t, src).Recognizers()
	text := "AB123 ab456"
	if got := surfaces(text, analyze(t, recs[0], text)); !reflect.DeepEqual(got, []string{"AB123"}) {
		t.Fatalf("(?-i) matches = %q, want only AB123", got)
	}
	text = "header\nID 42\nID 7\nfooter"
	if got := surfaces(text, analyze(t, recs[1], text)); !reflect.DeepEqual(got, []string{"ID 42", "ID 7"}) {
		t.Fatalf("multi-line matches = %q", got)
	}
}

// TestCustomRecognizer_SkipsZeroLength: a zero-width match (\b alone) is not a finding.
func TestCustomRecognizer_SkipsZeroLength(t *testing.T) {
	src := `version: 1
recognizers:
  - name: Boundary
    supported_entity: CODE
    supported_language: en
    patterns:
      - {name: boundary, regex: '\b', score: 0.7}
`
	if res := analyze(t, mustParse(t, src).Recognizers()[0], "ab cd"); len(res) != 0 {
		t.Fatalf("got %d zero-length findings: %+v", len(res), res)
	}
}

func TestCustomRecognizer_DenyList(t *testing.T) {
	proj := mustParse(t, validFile).Recognizers()[1]
	text := "Status of bluebird and NORDLICHT; Bluebirds is another word."
	res := analyze(t, proj, text)
	if got := surfaces(text, res); !reflect.DeepEqual(got, []string{"bluebird", "NORDLICHT"}) {
		t.Fatalf("deny-list matches = %q", got)
	}
	for _, r := range res {
		if r.Score != 0.8 || r.EntityType != "PROJECT" || r.RecognizerName != "Project codenames" {
			t.Fatalf("finding = %+v, want score 0.8, PROJECT, Project codenames", r)
		}
	}
}

func TestCustomRecognizer_DenyListScoreDefault(t *testing.T) {
	src := `version: 1
recognizers:
  - name: Titles
    supported_entity: TITLE
    supported_language: en
    deny_list: [Dr., Prof.]
`
	res := analyze(t, mustParse(t, src).Recognizers()[0], "Dr. Ada and Prof. Lin")
	if len(res) != 2 || res[0].Score != 1.0 {
		t.Fatalf("findings = %+v, want 2 at score 1.0", res)
	}
}

func TestCustomRecognizer_CancelledContext(t *testing.T) {
	emp := mustParse(t, validFile).Recognizers()[0]
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := emp.Analyze(ctx, "EMP-123456", nil, "en"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestWarnings_LowScoreWithoutContext(t *testing.T) {
	src := `version: 1
recognizers:
  - name: WeakNoContext
    supported_entity: ZIP
    supported_language: en
    patterns:
      - {name: zip, regex: '\b\d{5}\b', score: 0.05}
  - name: WeakWithContext
    supported_entity: ZIP
    supported_language: en
    patterns:
      - {name: zip, regex: '\b\d{5}\b', score: 0.05}
    context: [zip]
  - name: Strong
    supported_entity: CODE
    supported_language: en
    patterns:
      - {name: code, regex: '\bC\d{5}\b', score: 0.9}
`
	w := mustParse(t, src).Warnings(0.3)
	if len(w) != 1 || !strings.Contains(w[0].Message, `"WeakNoContext"`) || w[0].Line != 3 {
		t.Fatalf("warnings = %+v, want one for WeakNoContext at line 3", w)
	}
}

// rejection is one invalid file; the error must name the line and carry the fragment.
type rejection struct {
	name string
	src  string
	line int
	want string
}

func header(rest string) string { return "version: 1\n" + rest }

func recognizer(body string) string {
	return header("recognizers:\n  - name: R\n" + body)
}

const okBody = "    supported_entity: CODE\n    supported_language: en\n"
const okPattern = "    patterns:\n      - {name: p, regex: 'X\\d+', score: 0.5}\n"

var rejections = []rejection{
	// File level.
	{"empty file", "", 0, "file is empty"},
	{"comment only", "# nothing here\n", 0, "file is empty"},
	{"syntax error", "version: 1\nrecognizers: [\n", 2, "did not find expected"},
	{"unquoted star", recognizer("    supported_entity: CODE\n    supported_language: *\n" + okPattern), 5, `write "*" with quotes`},
	{"two documents", "version: 1\n---\nversion: 1\n", 2, "more than one YAML document"},
	{"top level is a list", "- version: 1\n", 1, "got a list, want a mapping (the top level of the file)"},
	{"missing version", "recognizers: []\n", 1, "version: missing"},
	{"unsupported version", "version: 2\n", 1, "unsupported version 2"},
	{"version as string", "version: \"1\"\n", 1, "got a string, want an integer"},
	{"unknown top-level key", header("recognisers: []\n"), 2, `unknown key "recognisers" at the top level`},
	{"presidio top-level key", header("global_regex_flags: 26\n"), 2, "regexes always use Presidio's default flags"},
	{"global deny list", header("deny_list: [x]\n"), 2, "global deny lists are not supported in version 1"},
	{"duplicate key", "version: 1\nversion: 1\n", 2, `mapping key "version" already defined`},

	// Recognizer keys and types.
	{"unknown recognizer key", recognizer(okBody + okPattern + "    scor: 1\n"), 8, `unknown key "scor" in a recognizer`},
	{"supported_entities", recognizer(okBody + okPattern + "    supported_entities: [A]\n"), 8, "exactly one supported_entity"},
	{"enabled key", recognizer(okBody + okPattern + "    enabled: false\n"), 8, `unknown key "enabled"`},
	{"unknown pattern key", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: 0.5, flags: 2}\n"), 7, `unknown key "flags" in a pattern`},
	{"recognizers not a list", header("recognizers: {name: R}\n"), 2, "got a mapping, want a list of recognizers"},
	{"patterns not a list", recognizer(okBody + "    patterns: X\\d+\n"), 6, "got a string, want a list of patterns"},
	{"context not a list", recognizer(okBody + okPattern + "    context: employee\n"), 8, "got a string, want a list of strings"},

	// Recognizer semantics.
	{"missing name", header("recognizers:\n  - supported_entity: CODE\n    supported_language: en\n" + okPattern), 3, "recognizers[0].name: missing"},
	{"name with spaces around", header("recognizers:\n  - name: ' R '\n" + okBody + okPattern), 3, "leading or trailing spaces"},
	{"name with control char", header("recognizers:\n  - name: \"R\\tX\"\n" + okBody + okPattern), 3, "control character"},
	{"duplicate name", header("recognizers:\n  - name: R\n" + okBody + okPattern + "  - name: R\n" + okBody + okPattern), 8, `"R" is already used by recognizers[0]`},
	{"NER suffix name", header("recognizers:\n  - name: MyNERRecognizer\n" + okBody + okPattern), 3, "model-backed NER recognizer"},
	{"GLiNER name", header("recognizers:\n  - name: GLiNERPool\n" + okBody + okPattern), 3, "model-backed NER recognizer"},
	{"validated name", header("recognizers:\n  - name: UKNHSRecognizer\n" + okBody + okPattern), 3, "checksum-validated"},
	{"deny-list provenance name", header("recognizers:\n  - name: DenyListScanner\n" + okBody + okPattern), 3, "request-level deny list"},
	{"predefined type", recognizer("    type: predefined\n" + okBody + okPattern), 4, `type "predefined" is not supported`},
	{"missing entity", recognizer("    supported_language: en\n" + okPattern), 3, "supported_entity: missing"},
	{"lower-case entity", recognizer("    supported_entity: employee_id\n    supported_language: en\n" + okPattern), 4, "not a valid entity type"},
	{"entity with dash", recognizer("    supported_entity: EMP-ID\n    supported_language: en\n" + okPattern), 4, "not a valid entity type"},
	{"missing language", recognizer("    supported_entity: CODE\n" + okPattern), 3, "supported_language: missing"},
	{"both language keys", recognizer(okBody + "    supported_languages: [de]\n" + okPattern), 6, "not both"},
	{"upper-case language", recognizer("    supported_entity: CODE\n    supported_language: EN\n" + okPattern), 5, `"EN" is not a valid language code`},
	{"three-letter language", recognizer("    supported_entity: CODE\n    supported_language: deu\n" + okPattern), 5, `"deu" is not a valid language code`},
	{"region language", recognizer("    supported_entity: CODE\n    supported_language: en-US\n" + okPattern), 5, `"en-US" is not a valid language code`},
	{"bad language in list", recognizer("    supported_entity: CODE\n    supported_languages: [en, German]\n" + okPattern), 5, `"German" is not a valid language code`},
	{"duplicate language", recognizer("    supported_entity: CODE\n    supported_languages: [en, en]\n" + okPattern), 5, `"en" is listed twice`},
	{"star with others", recognizer("    supported_entity: CODE\n    supported_languages: [en, \"*\"]\n" + okPattern), 5, "list it alone"},
	{"presidio per-language form", recognizer("    supported_entity: CODE\n    supported_languages:\n      - language: en\n        context: [x]\n" + okPattern), 6, "per-language entries"},
	{"no patterns and no deny list", recognizer(okBody), 3, "needs at least one of patterns or deny_list"},
	{"empty patterns and deny list", recognizer(okBody + "    patterns: []\n    deny_list: []\n"), 3, "needs at least one of patterns or deny_list"},

	// Patterns.
	{"pattern without name", recognizer(okBody + "    patterns:\n      - {regex: 'X', score: 0.5}\n"), 7, "patterns[0].name: missing"},
	{"pattern without regex", recognizer(okBody + "    patterns:\n      - {name: p, score: 0.5}\n"), 7, "patterns[0].regex: missing"},
	{"invalid regex", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X(\\d+', score: 0.5}\n"), 7, "invalid regex"},
	{"lookbehind regex", recognizer(okBody + "    patterns:\n      - {name: p, regex: '(?<=\\W)X', score: 0.5}\n"), 7, "no lookahead or lookbehind"},
	{"backreference regex", recognizer(okBody + "    patterns:\n      - {name: p, regex: '(a)\\1', score: 0.5}\n"), 7, "no backreferences"},
	{"empty-match regex", recognizer(okBody + "    patterns:\n      - {name: p, regex: '\\d*', score: 0.5}\n"), 7, "matches the empty string"},
	{"missing score", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X'}\n"), 7, "patterns[0].score: missing"},
	{"zero score", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: 0}\n"), 7, "0 is out of range"},
	{"negative score", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: -0.5}\n"), 7, "-0.5 is out of range"},
	{"score above one", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: 1.5}\n"), 7, "1.5 is out of range"},
	{"NaN score", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: .nan}\n"), 7, "NaN is out of range"},
	{"string score", recognizer(okBody + "    patterns:\n      - {name: p, regex: 'X', score: high}\n"), 7, "got a string, want a number"},

	// Context and deny list.
	{"empty context word", recognizer(okBody + okPattern + "    context: [staff, '']\n"), 8, "empty context word"},
	{"empty deny term", recognizer(okBody + "    deny_list: [Acme, ' ']\n"), 6, "empty deny-list term"},
	{"deny score without deny list", recognizer(okBody + okPattern + "    deny_list_score: 0.5\n"), 8, "set without a deny_list"},
	{"deny score out of range", recognizer(okBody + "    deny_list: [Acme]\n    deny_list_score: 2\n"), 7, "2 is out of range"},

	// Null list items, which yaml.v3 would otherwise drop silently.
	{"null recognizer item", header("recognizers:\n  - null\n"), 3, "empty list item"},
	{"bare dash recognizer item", header("recognizers:\n  -\n"), 3, "empty list item"},
	{"null pattern item", recognizer(okBody + "    patterns:\n      - ~\n"), 7, "empty list item"},
	{"null disable item", header("disable: [EmailRecognizer, null]\n"), 2, "empty list item"},
	{"null deny term", recognizer(okBody + "    deny_list: [Acme, ~]\n"), 6, "empty list item"},

	// Disable.
	{"empty disable entry", header("disable: ['']\n"), 2, "empty recognizer name"},
	{"disable entry with spaces", header("disable: [' EmailRecognizer']\n"), 2, "leading or trailing spaces"},
	{"disable listed twice", header("disable: [EmailRecognizer, EmailRecognizer]\n"), 2, "listed twice"},
	{"disable not a list", header("disable: EmailRecognizer\n"), 2, "got a string, want a list of strings"},
}

func TestParseRecognizers_Rejects(t *testing.T) {
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseRecognizers("bad.yaml", []byte(tc.src))
			if err == nil {
				t.Fatalf("accepted:\n%s\nrecognizers=%d disabled=%v", tc.src, len(cfg.Recognizers()), cfg.Disabled())
			}
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("error is %T, want *config.Error: %v", err, err)
			}
			if ce.Source != "bad.yaml" {
				t.Fatalf("Source = %q", ce.Source)
			}
			for _, is := range ce.Issues {
				if strings.Contains(is.String(), tc.want) && is.Line == tc.line {
					return
				}
			}
			t.Fatalf("no issue at line %d containing %q; got:\n%v", tc.line, tc.want, err)
		})
	}
}

// TestParseRecognizers_ReportsEveryIssue: one bad file lists all its problems.
func TestParseRecognizers_ReportsEveryIssue(t *testing.T) {
	src := header(`recognizers:
  - name: A
    supported_entity: lower
    supported_language: en
    patterns:
      - {name: p, regex: 'X(', score: 2}
  - name: B
    supported_entity: CODE
    supported_language: EN
    deny_list: ['']
`)
	_, err := ParseRecognizers("multi.yaml", []byte(src))
	var ce *Error
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v", err)
	}
	if len(ce.Issues) != 5 {
		t.Fatalf("got %d issues, want 5:\n%v", len(ce.Issues), err)
	}
	for i := 1; i < len(ce.Issues); i++ {
		if ce.Issues[i].Line < ce.Issues[i-1].Line {
			t.Fatalf("issues not sorted by line:\n%v", err)
		}
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "recognizer config multi.yaml is invalid (5 problems):") ||
		!strings.Contains(msg, "\n\tmulti.yaml:4:23: recognizers[0].supported_entity: ") {
		t.Fatalf("unexpected rendering:\n%s", msg)
	}
}

// TestParseRecognizers_NeverEchoesDenyTerms: error text must not repeat deny-list terms.
func TestParseRecognizers_NeverEchoesDenyTerms(t *testing.T) {
	for _, src := range []string{
		recognizer("    supported_entity: lower\n    supported_language: en\n    deny_list: [Jane Roe, '']\n    deny_list_score: 0\n"),
		recognizer(okBody + "    deny_list: Jane Roe\n"),
		recognizer(okBody + "    deny_list: [{Jane Roe: x}]\n"),
		recognizer(okBody + "    deny_list: \"Jane\\nRoe\"\n"),
		recognizer(okBody + "    deny_list: [*Jane]\n"),
		recognizer(okBody + "    deny_list: {Jane Roe: 1, Jane Roe: 2}\n"),
		recognizer(okBody + okPattern + "    Jane Roe: 1\n"),
	} {
		_, err := ParseRecognizers("bad.yaml", []byte(src))
		if err == nil {
			t.Fatalf("accepted:\n%s", src)
		}
		if strings.Contains(err.Error(), "Jane") {
			t.Fatalf("error echoes a deny-list term:\n%v", err)
		}
	}
}

// TestParseRecognizers_NeverEchoesRegexes: an invalid regex is described, not
// repeated.
func TestParseRecognizers_NeverEchoesRegexes(t *testing.T) {
	for _, re := range []string{`(?<=Patient )Jane Roe\b`, `Jane Roe((`, `Jane\8`} {
		src := recognizer(okBody + "    patterns:\n      - {name: p, regex: '" + re + "', score: 0.5}\n")
		_, err := ParseRecognizers("bad.yaml", []byte(src))
		if err == nil || !strings.Contains(err.Error(), "invalid regex") {
			t.Fatalf("regex %q: err = %v, want invalid regex", re, err)
		}
		if strings.Contains(err.Error(), "Jane") {
			t.Fatalf("error echoes the regex:\n%v", err)
		}
	}
}

func TestLoadRecognizers(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "ok.yaml")
	if err := os.WriteFile(good, []byte(validFile), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadRecognizers(good)
	if err != nil {
		t.Fatalf("LoadRecognizers: %v", err)
	}
	if cfg.Source() != good || len(cfg.Recognizers()) != 2 {
		t.Fatalf("Source=%q recognizers=%d", cfg.Source(), len(cfg.Recognizers()))
	}

	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("version: 1\nrecognisers: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadRecognizers(bad)
	if err == nil || !strings.Contains(err.Error(), bad+":2: unknown key") {
		t.Fatalf("err = %v, want %s:2: unknown key ...", err, bad)
	}

	if _, err := LoadRecognizers(filepath.Join(dir, "missing.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: err = %v, want ErrNotExist", err)
	}
	if _, err := LoadRecognizers(dir); err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("directory: err = %v", err)
	}

	big := filepath.Join(dir, "big.yaml")
	if err := os.WriteFile(big, make([]byte, MaxRecognizersConfigBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRecognizers(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("oversized file: err = %v", err)
	}
}
