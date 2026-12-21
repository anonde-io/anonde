package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime/debug"
	"sort"
	"strings"
	"sync"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/config"
)

// engine is built once per process. The analyzer engine is safe for
// concurrent use (the server shares one across requests).
var engine = sync.OnceValue(anonde.DefaultAnalyzerEngine)

// run is the whole CLI behind main, testable without a subprocess. It
// returns the process exit code.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usageText)
		return exitClean
	}
	if err != nil {
		fmt.Fprintf(stderr, "anonde-scan: %v\nRun 'anonde-scan --help' for usage.\n", err)
		return exitUsage
	}
	if opts.version {
		fmt.Fprintf(stdout, "anonde-scan %s\n", toolVersion())
		return exitClean
	}

	eng, err := scanEngine(opts.config, opts.threshold, stderr)
	if err != nil {
		// A config error lists every problem as file:line:col.
		fmt.Fprintf(stderr, "anonde-scan: %v\n", err)
		return exitUsage
	}
	supported := supportedEntities(eng, opts.languages)
	for _, lang := range opts.languages {
		if !languageKnown(eng, lang) {
			fmt.Fprintf(stderr, "anonde-scan: warning: no recognizer is specific to language %q; only language-independent recognizers run for it\n", lang)
		}
	}
	if opts.listEntities {
		for _, e := range supported {
			fmt.Fprintln(stdout, e)
		}
		return exitClean
	}
	// An entity no recognizer can emit would make the scan a silent no-op
	// for it, and the CI gate would pass. Reject it instead.
	for _, e := range opts.entities {
		if !contains(supported, e) {
			fmt.Fprintf(stderr, "anonde-scan: unknown entity %q for language %s; run 'anonde-scan --list-entities --language %s' for the list\n",
				e, strings.Join(opts.languages, ","), strings.Join(opts.languages, ","))
			return exitUsage
		}
	}

	rep := newScanner(eng, opts, stdin).scan(context.Background(), opts.paths)
	code := rep.exitCode()

	out := bufio.NewWriter(stdout)
	var werr error
	switch opts.format {
	case "json":
		werr = writeJSON(out, rep, code)
	case "github":
		werr = writeGitHub(out, rep)
	case "sarif":
		werr = writeSARIF(out, rep, code)
	default:
		werr = writeText(out, rep)
	}
	if werr == nil {
		werr = out.Flush()
	}
	writeDiagnostics(stderr, rep, opts)
	if werr != nil {
		fmt.Fprintf(stderr, "anonde-scan: error: writing the report: %v\n", werr)
		return exitError
	}
	return code
}

// scanEngine returns the engine to scan with: the shared default engine,
// or with --config a fresh one with the recognizer config applied (the
// shared engine is never changed). Custom recognizers whose findings
// --threshold drops are reported as warnings, as the server logs them.
func scanEngine(configPath string, threshold float64, stderr io.Writer) (*analyzer.AnalyzerEngine, error) {
	if configPath == "" {
		return engine(), nil
	}
	cfg, err := config.LoadRecognizers(configPath)
	if err != nil {
		return nil, err
	}
	eng := anonde.DefaultAnalyzerEngine()
	if err := cfg.Apply(eng.Registry); err != nil {
		return nil, err
	}
	for _, w := range cfg.Warnings(threshold) {
		fmt.Fprintf(stderr, "anonde-scan: warning: %s:%s\n", configPath, w)
	}
	return eng, nil
}

// supportedEntities lists, sorted, every entity type that a recognizer for
// one of langs (or for every language, "*") declares.
func supportedEntities(eng *analyzer.AnalyzerEngine, langs []string) []string {
	set := map[string]bool{}
	for _, lang := range langs {
		for _, r := range eng.Registry.GetByLanguage(lang) {
			for _, e := range r.SupportedEntities() {
				set[e] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// languageKnown reports whether at least one recognizer is registered for
// lang specifically (not only through the "*" wildcard).
func languageKnown(eng *analyzer.AnalyzerEngine, lang string) bool {
	for _, r := range eng.Registry.All() {
		for _, l := range r.SupportedLanguages() {
			if l == lang {
				return true
			}
		}
	}
	return false
}

// toolVersion is the module version plus the VCS revision when the binary
// was built from a checkout.
func toolVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	v := info.Main.Version
	if v == "" {
		v = "(devel)"
	}
	var rev string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	// Since Go 1.24 a build from a checkout already carries a pseudo-version
	// that embeds the revision; only "(devel)" builds need it appended.
	if rev != "" && v == "(devel)" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		if modified {
			rev += "-dirty"
		}
		v += " (" + rev + ")"
	}
	return v
}
