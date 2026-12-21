package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// writeText prints one grep-style line per finding:
//
//	path:line:col: ENTITY score=0.85 recognizer=Name [value="..."]
//
// Editors and terminals turn path:line:col into a link.
func writeText(w io.Writer, rep *report) error {
	for _, f := range rep.findings {
		line := fmt.Sprintf("%s:%d:%d: %s score=%.2f recognizer=%s",
			safePath(f.Path), f.Line, f.Column, f.EntityType, f.Score, f.Recognizer)
		if rep.showValues {
			line += " value=" + quoteForLog(f.Value)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// JSON report shape. Field names are snake_case like the anonde HTTP API.
// Arrays are always present (never null) so consumers can iterate without
// a nil check.
type jsonReport struct {
	Tool     jsonTool      `json:"tool"`
	Findings []jsonFinding `json:"findings"`
	Skipped  []jsonSkip    `json:"skipped"`
	Errors   []jsonError   `json:"errors"`
	Summary  jsonSummary   `json:"summary"`
}

type jsonTool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type jsonFinding struct {
	Path       string  `json:"path"`
	Line       int     `json:"line"`
	Column     int     `json:"column"`
	EndLine    int     `json:"end_line"`
	EndColumn  int     `json:"end_column"`
	StartByte  int     `json:"start_byte"`
	EndByte    int     `json:"end_byte"`
	EntityType string  `json:"entity_type"`
	Score      float64 `json:"score"`
	Recognizer string  `json:"recognizer"`
	// Value is a pointer so it is absent, not "", without --show-values.
	Value *string `json:"value,omitempty"`
}

type jsonSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Size   *int64 `json:"size_bytes,omitempty"`
}

type jsonError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type jsonSummary struct {
	FilesScanned      int            `json:"files_scanned"`
	FilesWithFindings int            `json:"files_with_findings"`
	FilesSkipped      int            `json:"files_skipped"`
	Findings          int            `json:"findings"`
	ByEntity          map[string]int `json:"by_entity"`
	Errors            int            `json:"errors"`
	// Unscanned counts errors plus text files over --max-file-bytes;
	// Complete is Unscanned == 0. Check Complete, not Errors, to know
	// whether every file was scanned.
	Unscanned int  `json:"unscanned"`
	Complete  bool `json:"complete"`
	FailOn    int  `json:"fail_on"`
	ExitCode  int  `json:"exit_code"`
}

func writeJSON(w io.Writer, rep *report, code int) error {
	out := jsonReport{
		Tool:     jsonTool{Name: "anonde-scan", Version: toolVersion()},
		Findings: make([]jsonFinding, 0, len(rep.findings)),
		Skipped:  make([]jsonSkip, 0, len(rep.skipped)),
		Errors:   make([]jsonError, 0, len(rep.errs)),
		Summary: jsonSummary{
			FilesScanned:      rep.filesScanned,
			FilesWithFindings: rep.filesWithFindings(),
			FilesSkipped:      len(rep.skipped),
			Findings:          len(rep.findings),
			ByEntity:          map[string]int{},
			Errors:            len(rep.errs),
			Unscanned:         rep.unscanned(),
			Complete:          rep.unscanned() == 0,
			FailOn:            rep.failOn,
			ExitCode:          code,
		},
	}
	for _, f := range rep.findings {
		jf := jsonFinding{
			Path: f.Path, Line: f.Line, Column: f.Column, EndLine: f.EndLine, EndColumn: f.EndColumn,
			StartByte: f.StartByte, EndByte: f.EndByte,
			EntityType: f.EntityType, Score: f.Score, Recognizer: f.Recognizer,
		}
		if rep.showValues {
			v := f.Value
			jf.Value = &v
		}
		out.Findings = append(out.Findings, jf)
		out.Summary.ByEntity[f.EntityType]++
	}
	for _, s := range rep.skipped {
		js := jsonSkip{Path: s.Path, Reason: s.Reason}
		if s.Size >= 0 {
			size := s.Size
			js.Size = &size
		}
		out.Skipped = append(out.Skipped, js)
	}
	for _, e := range rep.errs {
		out.Errors = append(out.Errors, jsonError{Path: e.Path, Message: errText(e.Err)})
	}
	return encodeLogSafeJSON(w, out)
}

// encodeLogSafeJSON writes v as indented JSON with every "##[" written as
// "#\u0023[". The document decodes to the same values, but a file name or
// value holding "##[" can no longer be read as a legacy GitHub Actions
// workflow command when the report is printed to a CI log. ("##[" only
// occurs inside JSON strings, so the replacement is always valid.)
func encodeLogSafeJSON(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(bytes.ReplaceAll(buf.Bytes(), []byte("##["), []byte(`#\u0023[`)))
	return err
}

// writeGitHub prints GitHub Actions workflow commands, one annotation per
// finding, plus an error per file that was not scanned: over the size cap
// or unreadable. Finding annotations follow the outcome: "error" when the
// findings fail the run (--fail-on), "warning" otherwise.
//
// Escaping follows @actions/core (toolkit packages/core/src/command.ts):
// message data escapes % CR LF; property values also escape : and ,. This
// keeps every command on one line, so a file name or value cannot inject a
// second workflow command. Each line is a well-formed "::" command, which
// the runner parses before trying its legacy "##[" syntax, so a "##[" in a
// file name or value inside these lines is not read as a command (it is
// neutralised everywhere else: see safePath).
func writeGitHub(w io.Writer, rep *report) error {
	level := "warning"
	if rep.failed() {
		level = "error"
	}
	for _, f := range rep.findings {
		msg := fmt.Sprintf("%s detected by %s (score %.2f)", f.EntityType, f.Recognizer, f.Score)
		if rep.showValues {
			msg += ": " + quoteForLog(f.Value)
		}
		_, err := fmt.Fprintf(w, "::%s file=%s,line=%d,endLine=%d,col=%d,endColumn=%d,title=%s::%s\n",
			level, ghProperty(f.Path), f.Line, f.EndLine, f.Column, f.EndColumn,
			ghProperty("PII: "+f.EntityType), ghData(msg))
		if err != nil {
			return err
		}
	}
	for _, s := range rep.skipped {
		if s.Reason != skipTooLarge {
			continue
		}
		if _, err := fmt.Fprintf(w, "::error file=%s,title=%s::%s\n",
			ghProperty(s.Path), ghProperty("anonde-scan could not scan a file"), ghData(skipMessage(s))); err != nil {
			return err
		}
	}
	for _, e := range rep.errs {
		if _, err := fmt.Fprintf(w, "::error file=%s,title=%s::%s\n",
			ghProperty(e.Path), ghProperty("anonde-scan could not scan a file"), ghData(errText(e.Err))); err != nil {
			return err
		}
	}
	return nil
}

func ghData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func ghProperty(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s)
}

// writeDiagnostics prints per-file errors, then a summary, to stderr. It
// never prints file content.
func writeDiagnostics(w io.Writer, rep *report, opts options) {
	for _, s := range rep.skipped {
		if s.Reason == skipTooLarge {
			fmt.Fprintf(w, "anonde-scan: error: %s: %s; raise --max-file-bytes or --exclude it\n", safePath(s.Path), skipMessage(s))
		}
	}
	for _, e := range rep.errs {
		fmt.Fprintf(w, "anonde-scan: error: %s: %s\n", safePath(e.Path), safePath(errText(e.Err)))
	}

	reasons := map[string]int{}
	for _, s := range rep.skipped {
		reasons[s.Reason]++
	}
	var parts []string
	for _, r := range []string{skipBinary, skipTooLarge, skipNotRegular} {
		if n := reasons[r]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ReplaceAll(r, "_", " ")))
		}
	}
	skipped := ""
	if len(parts) > 0 {
		skipped = fmt.Sprintf(", skipped %d (%s)", len(rep.skipped), strings.Join(parts, ", "))
	}
	fmt.Fprintf(w, "anonde-scan: %s in %s; scanned %s%s",
		plural(len(rep.findings), "finding"), plural(rep.filesWithFindings(), "file"),
		plural(rep.filesScanned, "file"), skipped)
	if len(rep.errs) > 0 {
		fmt.Fprintf(w, ", %s", plural(len(rep.errs), "error"))
	}
	fmt.Fprintln(w)

	switch {
	case rep.unscanned() > 0:
		fmt.Fprintf(w, "anonde-scan: scan incomplete: %s could not be scanned (exit %d)\n", plural(rep.unscanned(), "path"), exitError)
	case rep.failed():
		fmt.Fprintf(w, "anonde-scan: failed: %s, --fail-on is %d (exit %d)\n", plural(len(rep.findings), "finding"), opts.failOn, exitFindings)
	}
	if len(rep.findings) > 0 && !opts.showValues && (opts.format == "text" || opts.format == "github") {
		fmt.Fprintln(w, "anonde-scan: matched values are not printed; pass --show-values to print them")
	}
}

func skipMessage(s skipEntry) string {
	if s.Size >= 0 {
		return fmt.Sprintf("not scanned: %d bytes is over --max-file-bytes %d", s.Size, s.Limit)
	}
	return fmt.Sprintf("not scanned: more than --max-file-bytes %d", s.Limit)
}

// errText renders an error without repeating the path: the caller prints
// the path already.
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Op + ": " + pe.Err.Error()
	}
	return err.Error()
}

// safePath returns p unchanged when it is safe to print on its own line
// of a CI log, and quoted (see quoteForLog) otherwise: when it holds invalid
// UTF-8 or control characters (which could rewrite the terminal or split
// the line), starts with "::" after leading spaces (the GitHub Actions
// runner trims a line and parses "::cmd" as a workflow command), or holds
// "##[" anywhere (the runner's legacy command syntax, matched anywhere in a
// line). Used for every path and error text printed in text format and on
// standard error.
func safePath(p string) string {
	if !utf8.ValidString(p) || strings.Contains(p, "##[") ||
		strings.HasPrefix(strings.TrimLeftFunc(p, unicode.IsSpace), "::") {
		return quoteForLog(p)
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return quoteForLog(p)
		}
	}
	return p
}

// quoteForLog Go-quotes s and writes "##[" as "#\x23[": still a valid Go
// string literal for the same text, but no longer the runner's legacy
// command marker. Quoting alone does not help there, because the runner
// looks for "##[" anywhere in a line.
func quoteForLog(s string) string {
	return strings.ReplaceAll(strconv.Quote(s), "##[", `#\x23[`)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// sortedEntityTypes returns the distinct entity types of the findings.
func sortedEntityTypes(findings []finding) []string {
	set := map[string]bool{}
	for _, f := range findings {
		set[f.EntityType] = true
	}
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}
