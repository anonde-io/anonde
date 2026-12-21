// Package config loads anonde's file-based configuration.
//
// Today it holds one file type: the recognizer config, a YAML file that
// adds custom pattern and deny-list recognizers and turns built-in
// recognizers off, without writing Go. The anonde server reads it from
// the path in ANONDE_RECOGNIZERS_CONFIG at boot. Library users load it
// themselves and apply it to their engine's registry:
//
//	engine := anonde.DefaultAnalyzerEngine()
//	cfg, err := config.LoadRecognizers("/etc/anonde/recognizers/recognizers.yaml")
//	if err != nil {
//		log.Fatal(err)
//	}
//	if err := cfg.Apply(engine.Registry); err != nil {
//		log.Fatal(err)
//	}
//
// The schema (version 1) follows Presidio's ad-hoc recognizer YAML where
// the semantics carry over: name, supported_entity, supported_language,
// patterns (name, regex, score), context, deny_list, deny_list_score. It
// adds disable, a list of built-in recognizer names to turn off. The full
// reference is docs/CONFIG.md.
//
// Validation fails fast. Unknown keys, invalid regexes, out-of-range
// scores, unknown or model-backed names under disable, and names that
// clash with a built-in are all errors, reported with file:line
// positions. A key the loader cannot honour is never accepted silently:
// a recognizer config that does nothing while the operator believes it
// works is a PII leak.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// RecognizersConfigEnv is the environment variable the anonde server reads
// the recognizer config path from. Unset or empty means no config file.
const RecognizersConfigEnv = "ANONDE_RECOGNIZERS_CONFIG"

// RecognizersSchemaVersion is the only schema version this package reads.
const RecognizersSchemaVersion = 1

// MaxRecognizersConfigBytes caps the size of a recognizer config file.
const MaxRecognizersConfigBytes = 16 << 20

// regexFlags is prepended to every pattern regex. It mirrors Presidio's
// default global_regex_flags (re.DOTALL | re.MULTILINE | re.IGNORECASE),
// so a regex ported from a Presidio recognizer matches the same text. A
// regex can switch a flag off for itself, e.g. "(?-i)" for case-sensitive.
const regexFlags = "(?ims)"

var (
	entityTypeRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	languageRE   = regexp.MustCompile(`^[a-z]{2}$`)
)

const (
	maxNameRunes   = 128
	maxEntityBytes = 64
)

// reservedNames are recognizer-name provenance values the engine already
// stamps on findings. A custom recognizer must not reuse them.
var reservedNames = map[string]string{
	"DenyListScanner":    "the request-level deny list",
	"DenyListRecognizer": "the built-in deny-list recognizer",
}

// fileSpec, recognizerSpec and patternSpec are the decode targets. They
// are decoded with yaml.v3's KnownFields(true), so a key not listed here
// is an error, never silently ignored.
type fileSpec struct {
	Version     *int             `yaml:"version"`
	Recognizers []recognizerSpec `yaml:"recognizers"`
	Disable     []string         `yaml:"disable"`
}

type recognizerSpec struct {
	Name               string        `yaml:"name"`
	Type               string        `yaml:"type"`
	SupportedEntity    string        `yaml:"supported_entity"`
	SupportedLanguage  string        `yaml:"supported_language"`
	SupportedLanguages languageList  `yaml:"supported_languages"`
	Patterns           []patternSpec `yaml:"patterns"`
	Context            []string      `yaml:"context"`
	DenyList           []string      `yaml:"deny_list"`
	DenyListScore      *float64      `yaml:"deny_list_score"`
}

type patternSpec struct {
	Name  string   `yaml:"name"`
	Regex string   `yaml:"regex"`
	Score *float64 `yaml:"score"`
}

// languageList decodes supported_languages. Presidio also accepts a list
// of {language, context} mappings there; version 1 does not, and says so
// instead of failing with a bare type error.
type languageList []string

func (l *languageList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: supported_languages must be a list of language codes", n.Line)}}
	}
	var out languageList
	var errs []string
	for _, item := range n.Content {
		switch item.Kind {
		case yaml.ScalarNode:
			out = append(out, item.Value)
		case yaml.MappingNode:
			errs = append(errs, fmt.Sprintf("line %d: supported_languages entries must be plain language codes; "+
				"per-language entries ({language, context}) are not supported in version 1, "+
				"put the context words under the recognizer's context key", item.Line))
		default:
			errs = append(errs, fmt.Sprintf("line %d: supported_languages entries must be plain language codes", item.Line))
		}
	}
	if len(errs) > 0 {
		return &yaml.TypeError{Errors: errs}
	}
	*l = out
	return nil
}

// RecognizerConfig is a parsed and validated recognizer config file. Its
// custom recognizers are compiled and ready to register; Apply adds them
// to a registry and removes the disabled built-ins.
type RecognizerConfig struct {
	source  string
	custom  []customEntry
	disable []disableEntry
}

type customEntry struct {
	rec    *fileRecognizer
	path   string
	name   *yaml.Node // position of the name, for errors found by Apply
	scores []float64  // every score the recognizer can emit
}

type disableEntry struct {
	name string
	path string
	node *yaml.Node
}

// Source returns the file path (or the name given to ParseRecognizers).
func (c *RecognizerConfig) Source() string { return c.source }

// Recognizers returns the custom recognizers the file defines, in file
// order. Each implements analyzer.EntityRecognizer and
// analyzer.ContextProvider.
func (c *RecognizerConfig) Recognizers() []analyzer.EntityRecognizer {
	out := make([]analyzer.EntityRecognizer, len(c.custom))
	for i, e := range c.custom {
		out[i] = e.rec
	}
	return out
}

// Disabled returns the built-in recognizer names listed under disable, in
// file order.
func (c *RecognizerConfig) Disabled() []string {
	out := make([]string, len(c.disable))
	for i, d := range c.disable {
		out[i] = d.name
	}
	return out
}

// Warnings reports custom recognizers whose findings a request at
// scoreThreshold drops unless a context word boosts them: a pattern or
// deny-list score below the threshold on a recognizer with no context
// words. Those findings still surface when a request lowers
// score_threshold, so this is a warning, not an error. The anonde server
// logs them at boot.
func (c *RecognizerConfig) Warnings(scoreThreshold float64) []Issue {
	var out []Issue
	for _, e := range c.custom {
		if len(e.rec.context) > 0 {
			continue
		}
		for _, s := range e.scores {
			if s >= scoreThreshold {
				continue
			}
			is := Issue{Path: e.path, Message: fmt.Sprintf(
				"recognizer %q has a score of %g, below the default score threshold %g, and no context words to boost it: "+
					"its findings are dropped unless a request lowers score_threshold", e.rec.name, s, scoreThreshold)}
			if e.name != nil {
				is.Line, is.Column = e.name.Line, e.name.Column
			}
			out = append(out, is)
			break
		}
	}
	return out
}

// LoadRecognizers reads and validates the recognizer config at path. A
// validation failure is an *Error listing every problem with its line.
func LoadRecognizers(path string) (*RecognizerConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("recognizer config: %w", err)
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return nil, fmt.Errorf("recognizer config %s: is a directory, want a YAML file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxRecognizersConfigBytes+1))
	if err != nil {
		return nil, fmt.Errorf("recognizer config %s: %w", path, err)
	}
	if len(data) > MaxRecognizersConfigBytes {
		return nil, fmt.Errorf("recognizer config %s: larger than %d bytes", path, MaxRecognizersConfigBytes)
	}
	return ParseRecognizers(path, data)
}

// ParseRecognizers validates a recognizer config held in memory. source
// names it in error messages (usually the file path).
func ParseRecognizers(source string, data []byte) (*RecognizerConfig, error) {
	var is issues

	// Pass 1: parse into a node tree. Catches syntax errors and extra
	// documents, and keeps positions for the semantic checks below.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			is.add(nil, "", "file is empty; it needs at least \"version: %d\"", RecognizersSchemaVersion)
		} else {
			is = append(is, decodeIssues(err)...)
		}
		return nil, is.err(source)
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		is.add(&extra, "", "the file holds more than one YAML document (---); put everything in one document")
		return nil, is.err(source)
	case !errors.Is(err, io.EOF):
		is = append(is, decodeIssues(err)...)
		return nil, is.err(source)
	}

	// yaml.v3 drops null list items ("- " or "- null") while decoding, so
	// "recognizers: [null]" would load as an empty, silently inert file.
	// Reject them from the node tree instead.
	nullListItems(&is, &doc)
	if len(is) > 0 {
		return nil, is.err(source)
	}

	// Pass 2: strict decode into the typed spec. KnownFields(true) turns
	// every key the loader does not know into an error.
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var spec fileSpec
	if err := strict.Decode(&spec); err != nil {
		return nil, decodeIssues(err).err(source)
	}

	root := &doc
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if spec.Version == nil {
		is.add(root, "version", "missing; add \"version: %d\" at the top of the file", RecognizersSchemaVersion)
		return nil, is.err(source)
	}
	if *spec.Version != RecognizersSchemaVersion {
		is.add(lookup(root, "version"), "version", "unsupported version %d; this anonde reads version %d",
			*spec.Version, RecognizersSchemaVersion)
		return nil, is.err(source)
	}

	cfg := &RecognizerConfig{source: source}
	seen := map[string]string{}
	for i, rs := range spec.Recognizers {
		path := fmt.Sprintf("recognizers[%d]", i)
		node := lookup(root, "recognizers", i)
		rec, scores := buildRecognizer(&is, node, path, rs)
		if rec == nil {
			continue
		}
		nameNode := lookup(node, "name")
		if first, dup := seen[rec.name]; dup {
			is.add(nameNode, path+".name", "recognizer name %q is already used by %s; names must be unique", rec.name, first)
			continue
		}
		seen[rec.name] = path
		cfg.custom = append(cfg.custom, customEntry{rec: rec, path: path, name: nameNode, scores: scores})
	}

	listed := map[string]bool{}
	for i, name := range spec.Disable {
		path := fmt.Sprintf("disable[%d]", i)
		node := lookup(root, "disable", i)
		switch {
		case strings.TrimSpace(name) == "":
			is.add(node, path, "empty recognizer name")
			continue
		case name != strings.TrimSpace(name):
			is.add(node, path, "recognizer name %q has leading or trailing spaces", name)
			continue
		case listed[name]:
			is.add(node, path, "%q is listed twice", name)
			continue
		}
		listed[name] = true
		cfg.disable = append(cfg.disable, disableEntry{name: name, path: path, node: node})
	}

	if err := is.err(source); err != nil {
		return nil, err
	}
	return cfg, nil
}

// buildRecognizer validates one recognizer entry and compiles it. It
// returns nil when the entry has any problem (each one recorded in is),
// plus every score the recognizer can emit.
func buildRecognizer(is *issues, node *yaml.Node, path string, rs recognizerSpec) (*fileRecognizer, []float64) {
	before := len(*is)
	at := func(key string) *yaml.Node {
		if n := lookup(node, key); n != nil {
			return n
		}
		return node
	}

	name := rs.Name
	switch {
	case strings.TrimSpace(name) == "":
		is.add(node, path+".name", "missing; every recognizer needs a unique name")
	case name != strings.TrimSpace(name):
		is.add(at("name"), path+".name", "%q has leading or trailing spaces", name)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		is.add(at("name"), path+".name", "contains a control character")
	case utf8.RuneCountInString(name) > maxNameRunes:
		is.add(at("name"), path+".name", "longer than %d characters", maxNameRunes)
	default:
		if reason := reservedName(name); reason != "" {
			is.add(at("name"), path+".name", "%q cannot be used: %s; pick another name", name, reason)
		}
	}

	if rs.Type != "" && rs.Type != "custom" {
		is.add(at("type"), path+".type", "type %q is not supported: only custom recognizers can be defined here; "+
			"built-in recognizers are always on (turn one off with disable)", rs.Type)
	}

	entity := rs.SupportedEntity
	switch {
	case entity == "":
		is.add(node, path+".supported_entity", "missing; set the entity type this recognizer emits, e.g. EMPLOYEE_ID")
	case len(entity) > maxEntityBytes || !entityTypeRE.MatchString(entity):
		is.add(at("supported_entity"), path+".supported_entity",
			"%q is not a valid entity type: use upper-case letters, digits and underscores, starting with a letter (at most %d characters), e.g. EMPLOYEE_ID",
			entity, maxEntityBytes)
	}

	languages := validateLanguages(is, node, path, rs)

	if len(rs.Patterns) == 0 && len(rs.DenyList) == 0 {
		is.add(node, path, "needs at least one of patterns or deny_list")
	}

	var scores []float64
	var patterns []filePattern
	for j, ps := range rs.Patterns {
		ppath := fmt.Sprintf("%s.patterns[%d]", path, j)
		pnode := lookup(node, "patterns", j)
		p, ok := buildPattern(is, pnode, ppath, ps)
		if ok {
			patterns = append(patterns, p)
			scores = append(scores, p.score)
		}
	}

	for j, w := range rs.Context {
		if strings.TrimSpace(w) == "" {
			is.add(lookup(node, "context", j), fmt.Sprintf("%s.context[%d]", path, j), "empty context word")
		}
	}

	for j, t := range rs.DenyList {
		if strings.TrimSpace(t) == "" {
			is.add(lookup(node, "deny_list", j), fmt.Sprintf("%s.deny_list[%d]", path, j), "empty deny-list term")
		}
	}
	denyScore := 1.0
	if rs.DenyListScore != nil {
		denyScore = *rs.DenyListScore
		switch {
		case len(rs.DenyList) == 0:
			is.add(at("deny_list_score"), path+".deny_list_score", "set without a deny_list; remove it or add deny_list terms")
		case !validScore(denyScore):
			is.add(at("deny_list_score"), path+".deny_list_score", "%v is out of range; a score must be greater than 0 and at most 1", denyScore)
		}
	}
	if len(rs.DenyList) > 0 {
		scores = append(scores, denyScore)
	}

	if len(*is) > before {
		return nil, nil
	}
	rec := &fileRecognizer{
		name:      name,
		entity:    entity,
		languages: languages,
		patterns:  patterns,
		denyScore: denyScore,
	}
	for _, w := range rs.Context {
		rec.context = append(rec.context, strings.TrimSpace(w))
	}
	if len(rs.DenyList) > 0 {
		rec.deny = recognizers.NewDenyListRecognizer(rs.DenyList, entity)
	}
	return rec, scores
}

func validateLanguages(is *issues, node *yaml.Node, path string, rs recognizerSpec) []string {
	single, list := rs.SupportedLanguage, rs.SupportedLanguages
	switch {
	case single != "" && list != nil:
		is.add(lookup(node, "supported_languages"), path,
			"set supported_language or supported_languages, not both")
		return nil
	case single == "" && len(list) == 0:
		is.add(node, path+".supported_language",
			"missing; set the language code this recognizer runs for (e.g. \"en\"), "+
				"a list under supported_languages, or \"*\" (quoted) for every language")
		return nil
	}
	if single != "" {
		if !validLanguage(single) {
			is.add(lookup(node, "supported_language"), path+".supported_language", "%s", languageMessage(single))
			return nil
		}
		return []string{single}
	}
	seen := map[string]bool{}
	ok := true
	for j, l := range list {
		lpath := fmt.Sprintf("%s.supported_languages[%d]", path, j)
		lnode := lookup(node, "supported_languages", j)
		switch {
		case !validLanguage(l):
			is.add(lnode, lpath, "%s", languageMessage(l))
			ok = false
		case seen[l]:
			is.add(lnode, lpath, "%q is listed twice", l)
			ok = false
		case l == "*" && len(list) > 1:
			is.add(lnode, lpath, "\"*\" already means every language; list it alone")
			ok = false
		}
		seen[l] = true
	}
	if !ok {
		return nil
	}
	return append([]string(nil), list...)
}

func validLanguage(l string) bool { return l == "*" || languageRE.MatchString(l) }

func languageMessage(l string) string {
	return fmt.Sprintf("%q is not a valid language code: use a two-letter lower-case ISO 639-1 code "+
		"(e.g. \"en\", \"de\"), or \"*\" (quoted) for every language", l)
}

func buildPattern(is *issues, node *yaml.Node, path string, ps patternSpec) (filePattern, bool) {
	before := len(*is)
	at := func(key string) *yaml.Node {
		if n := lookup(node, key); n != nil {
			return n
		}
		return node
	}
	if strings.TrimSpace(ps.Name) == "" {
		is.add(node, path+".name", "missing; every pattern needs a name")
	}
	var re *regexp.Regexp
	if ps.Regex == "" {
		is.add(node, path+".regex", "missing")
	} else if _, err := regexp.Compile(ps.Regex); err != nil {
		is.add(at("regex"), path+".regex", "invalid regex: %v%s", err, re2Hint(ps.Regex))
	} else if compiled, err := regexp.Compile(regexFlags + ps.Regex); err != nil {
		is.add(at("regex"), path+".regex", "invalid regex with the default flags %s: %v", regexFlags, err)
	} else if compiled.MatchString("") {
		is.add(at("regex"), path+".regex", "matches the empty string, so it would report zero-length findings; "+
			"make at least one character required")
	} else {
		re = compiled
	}
	var score float64
	if ps.Score == nil {
		is.add(node, path+".score", "missing; set a score greater than 0 and at most 1")
	} else if score = *ps.Score; !validScore(score) {
		is.add(at("score"), path+".score", "%v is out of range; a score must be greater than 0 and at most 1", score)
	}
	if len(*is) > before {
		return filePattern{}, false
	}
	return filePattern{name: ps.Name, re: re, score: score}, true
}

func validScore(s float64) bool { return !math.IsNaN(s) && s > 0 && s <= 1 }

// re2Hint points Presidio users at the RE2 features Python's regex
// module has and Go's does not.
func re2Hint(re string) string {
	for _, tok := range []string{"(?<=", "(?<!", "(?=", "(?!"} {
		if strings.Contains(re, tok) {
			return " (Go's RE2 syntax has no lookahead or lookbehind; match the surrounding text or use \\b instead)"
		}
	}
	if regexp.MustCompile(`\\[1-9]`).MatchString(re) {
		return " (Go's RE2 syntax has no backreferences)"
	}
	if strings.Contains(re, `\Z`) {
		return " (use \\z for end of text in Go's RE2 syntax)"
	}
	return ""
}

// reservedName says why name cannot be a custom recognizer's name, or ""
// when it can. Names the engine treats specially are reserved: a custom
// recognizer with one would be skipped by disable_ner, fail requests
// closed on error, win NER-preferred conflicts, or gain the checksum
// carve-out of a validated recognizer it is not.
func reservedName(name string) string {
	if modelBacked(name) {
		return "the engine treats this name as a model-backed NER recognizer"
	}
	if analyzer.IsValidatedStructuredName(name) {
		return "it is a built-in checksum-validated recognizer"
	}
	if what, ok := reservedNames[name]; ok {
		return "the engine stamps it on findings from " + what
	}
	return ""
}

// modelBacked reports whether the engine would treat a recognizer called
// name as model-backed NER. The "NERRecognizer" suffix is the engine's
// disable_ner rule; HasNERRecognizer is asked with its own predicate (it
// also covers the GLiNER pool names), so a future NER name is caught
// without a list to keep in sync here.
func modelBacked(name string) bool {
	if strings.HasSuffix(name, "NERRecognizer") {
		return true
	}
	reg := analyzer.NewRecognizerRegistry()
	reg.Add(namedOnly(name))
	return analyzer.HasNERRecognizer(analyzer.NewAnalyzerEngine(reg))
}

// nullListItems records an issue for every null item of every list in
// the tree. No list in the schema has a meaningful null item.
func nullListItems(is *issues, n *yaml.Node) {
	if n == nil {
		return
	}
	for _, c := range n.Content {
		if n.Kind == yaml.SequenceNode && c.Kind == yaml.ScalarNode && c.Tag == "!!null" {
			is.add(c, "", "empty list item; remove the dash or give the item a value")
			continue
		}
		nullListItems(is, c)
	}
}

// lookup walks a node tree by mapping keys (string) and sequence indexes
// (int). It returns nil when the path does not exist.
func lookup(n *yaml.Node, path ...any) *yaml.Node {
	for _, step := range path {
		if n == nil {
			return nil
		}
		if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
			n = n.Content[0]
		}
		switch s := step.(type) {
		case string:
			if n.Kind != yaml.MappingNode {
				return nil
			}
			var next *yaml.Node
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == s {
					next = n.Content[i+1]
					break
				}
			}
			n = next
		case int:
			if n.Kind != yaml.SequenceNode || s < 0 || s >= len(n.Content) {
				return nil
			}
			n = n.Content[s]
		default:
			return nil
		}
	}
	return n
}
