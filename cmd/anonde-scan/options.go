package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// Exit codes. They are part of the CLI contract: CI pipelines branch on
// them, so changing one is a breaking change. docs/CLI.md documents them and
// run_test.go pins each one.
const (
	// exitClean: the scan completed and the number of findings is below
	// --fail-on (or --fail-on is 0).
	exitClean = 0
	// exitFindings: the scan completed and found at least --fail-on findings.
	exitFindings = 1
	// exitUsage: invalid flags or arguments, or a --config file that does
	// not load or apply. Nothing was scanned.
	exitUsage = 2
	// exitError: the scan is incomplete. At least one path could not be
	// read or analyzed, a text file was over --max-file-bytes, or the report
	// could not be written. Takes precedence over exitFindings.
	exitError = 3
)

const (
	// defaultThreshold matches the anonde server's default score floor
	// (core.DefaultScoreThreshold; a test keeps the two equal), so the CLI
	// and the server report the same findings for the same text.
	defaultThreshold = 0.3
	// defaultMaxFileBytes matches the server's default request cap
	// (internal/api DefaultMaxRequestBytes, 10 MiB, env MAX_CONTENT_BYTES).
	defaultMaxFileBytes int64 = 10 << 20
	// defaultLanguage matches analyzer.AnalysisConfig's default.
	defaultLanguage = "en"
)

var validFormats = []string{"text", "json", "github", "sarif"}

const usageText = `Usage: anonde-scan [flags] PATH...

Scan files and directories for PII with the anonde patterns engine (no NER,
no CGO). Directories are walked recursively. PATH "-" reads standard input.
Matched values are not printed unless --show-values is set.

Flags:
  --format FORMAT        output format: text, json, github, sarif (default text)
  --entities LIST        only report these entity types, comma-separated and
                         repeatable (default: all; see --list-entities)
  --language LIST        recognizer language(s), comma-separated (default en);
                         with several, each runs and the results are merged;
                         "en-US" and "en_US" mean "en"
  --threshold SCORE      minimum score, 0 to 1 (default 0.3, the server default)
  --allow VALUE          never report a match equal to VALUE (case-insensitive);
                         repeatable
  --exclude GLOB         skip files and directories whose name or path matches
                         GLOB (path/filepath.Match syntax); repeatable
  --config FILE          recognizer config file (the server's
                         ANONDE_RECOGNIZERS_CONFIG format, docs/CONFIG.md):
                         add custom recognizers, disable built-ins
  --max-file-bytes N     do not read text files larger than N bytes; such a
                         file makes the scan incomplete (exit 3), so raise N
                         or --exclude it (default 10485760, the server default)
  --fail-on N            exit 1 when there are at least N findings; 0 never
                         fails on findings (default 1)
  --show-values          print matched values in clear text (off by default:
                         CI logs are often public)
  --list-entities        print the entity types for --language and exit
  --version              print the version and exit
  -h, --help             print this help and exit

Exit codes:
  0  no findings, or fewer than --fail-on
  1  at least --fail-on findings
  2  invalid flags or arguments, or an invalid --config file; nothing was
     scanned
  3  the scan is incomplete: a path could not be read or analyzed, a text
     file was over --max-file-bytes, or output failed (takes precedence
     over 1)

Directories named .git, .hg and .svn are skipped. Files whose first 8000
bytes contain a NUL byte are treated as binary and skipped, unless they
start with a UTF-16 byte order mark (then they are decoded and scanned).
Symbolic links found while walking a directory are not followed.

When paths come from another program (xargs, git ls-files), end the flags
with "--" so a file named like a flag is read as a path.
`

// options is the validated command line.
type options struct {
	format       string
	entities     []string // upper-cased; empty means all
	languages    []string // lower-cased; never empty after parsing
	threshold    float64
	allow        []string
	exclude      []string
	config       string // recognizer config file; "" = built-ins only
	maxFileBytes int64
	failOn       int
	showValues   bool
	listEntities bool
	version      bool
	paths        []string
}

// listFlag is a repeatable string flag. With split set, each value is also
// split on commas, so "--entities A,B --entities C" yields [A B C].
type listFlag struct {
	values *[]string
	split  bool
	norm   func(string) string
}

func (l listFlag) String() string {
	if l.values == nil {
		return ""
	}
	return strings.Join(*l.values, ",")
}

func (l listFlag) Set(s string) error {
	parts := []string{s}
	if l.split {
		parts = strings.Split(s, ",")
	}
	added := 0
	for _, p := range parts {
		if l.split {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
		}
		if l.norm != nil {
			p = l.norm(p)
		}
		*l.values = append(*l.values, p)
		added++
	}
	if added == 0 {
		return errors.New("empty value")
	}
	return nil
}

func newFlagSet(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("anonde-scan", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // run prints usage and errors itself
	fs.StringVar(&o.format, "format", "text", "")
	fs.Var(listFlag{values: &o.entities, split: true, norm: strings.ToUpper}, "entities", "")
	fs.Var(listFlag{values: &o.languages, split: true, norm: primaryLanguage}, "language", "")
	fs.Float64Var(&o.threshold, "threshold", defaultThreshold, "")
	fs.Var(listFlag{values: &o.allow}, "allow", "")
	fs.Var(listFlag{values: &o.exclude}, "exclude", "")
	fs.Func("config", "", func(v string) error {
		if strings.TrimSpace(v) == "" {
			return errors.New("empty path")
		}
		o.config = v
		return nil
	})
	fs.Int64Var(&o.maxFileBytes, "max-file-bytes", defaultMaxFileBytes, "")
	fs.IntVar(&o.failOn, "fail-on", 1, "")
	fs.BoolVar(&o.showValues, "show-values", false, "")
	fs.BoolVar(&o.listEntities, "list-entities", false, "")
	fs.BoolVar(&o.version, "version", false, "")
	return fs
}

// parseArgs parses and validates the command line. It returns flag.ErrHelp
// when help was requested. Flags and paths may be interleaved
// ("anonde-scan . --format json"); everything after "--" is a path.
func parseArgs(args []string) (options, error) {
	var o options
	fs := newFlagSet(&o)
	flagArgs, paths := splitArgs(fs, args)
	if err := fs.Parse(flagArgs); err != nil {
		return o, err
	}
	o.paths = paths

	if len(o.languages) == 0 {
		o.languages = []string{defaultLanguage}
	}
	o.languages = dedupe(o.languages)
	o.entities = dedupe(o.entities)

	if !contains(validFormats, o.format) {
		return o, fmt.Errorf("invalid --format %q: want one of %s", o.format, strings.Join(validFormats, ", "))
	}
	// Written as a positive range check so NaN is rejected too.
	if !(o.threshold >= 0 && o.threshold <= 1) {
		return o, fmt.Errorf("invalid --threshold %v: want a number from 0 to 1", o.threshold)
	}
	if o.maxFileBytes <= 0 {
		return o, fmt.Errorf("invalid --max-file-bytes %d: want a positive number of bytes", o.maxFileBytes)
	}
	if o.failOn < 0 {
		return o, fmt.Errorf("invalid --fail-on %d: want 0 or more", o.failOn)
	}
	for _, p := range o.exclude {
		if p == "" {
			return o, errors.New("invalid --exclude: empty pattern")
		}
		if _, err := filepath.Match(p, ""); err != nil {
			return o, fmt.Errorf("invalid --exclude %q: %v", p, err)
		}
	}
	for _, a := range o.allow {
		if strings.TrimSpace(a) == "" {
			return o, errors.New("invalid --allow: empty value")
		}
	}
	if len(o.paths) == 0 && !o.listEntities && !o.version {
		return o, errors.New("no paths given (use \"-\" to read standard input)")
	}
	return o, nil
}

// splitArgs separates flags (with their values) from positional paths, so
// flags may follow paths. The standard flag package stops at the first
// positional argument; scanners are routinely called as "tool PATH --flag".
// Unknown flags are passed through so fs.Parse reports them.
func splitArgs(fs *flag.FlagSet, args []string) (flagArgs, paths []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return flagArgs, append(paths, args[i+1:]...)
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			paths = append(paths, a)
			continue
		}
		flagArgs = append(flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return flagArgs, paths
}

// primaryLanguage lower-cases a language tag and keeps its primary subtag
// (BCP 47 "en-US" or POSIX "en_US" -> "en"), which is how recognizers
// declare their languages. Without this, "en-US" would match no
// language-specific recognizer and quietly run only the universal ones.
func primaryLanguage(tag string) string {
	tag = strings.ToLower(tag)
	if i := strings.IndexAny(tag, "-_"); i > 0 {
		tag = tag[:i]
	}
	return tag
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
