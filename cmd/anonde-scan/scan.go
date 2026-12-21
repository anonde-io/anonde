package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"

	"github.com/anonde-io/anonde/analyzer"
)

// binarySniffBytes is how much of a file is checked for a NUL byte to decide
// that it is binary. It is git's heuristic: FIRST_FEW_BYTES = 8000 in
// buffer_is_binary (git/git xdiff-interface.c).
const binarySniffBytes = 8000

// stdinPath is the display path for "-".
const stdinPath = "stdin"

// vcsDirs are skipped while walking: version-control metadata, not content.
var vcsDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// Skip reasons, as they appear in the JSON report.
const (
	skipBinary     = "binary"
	skipTooLarge   = "too_large"
	skipNotRegular = "not_regular"
)

// finding is one reported PII match. Line and column are 1-based; columns
// count Unicode code points. EndColumn is exclusive (one past the last
// character), as in SARIF. StartByte and EndByte are byte offsets into the
// file, end exclusive.
type finding struct {
	Path       string
	Line       int
	Column     int
	EndLine    int
	EndColumn  int
	StartByte  int
	EndByte    int
	EntityType string
	Score      float64
	Recognizer string
	// Value is the matched text. It is only filled with --show-values, so
	// no writer can print it by accident.
	Value string
}

type skipEntry struct {
	Path   string
	Reason string
	// Size in bytes, or -1 when unknown (standard input, pipes).
	Size int64
	// Limit is --max-file-bytes, set for too_large skips.
	Limit int64
}

type errEntry struct {
	Path string
	Err  error
}

// report is the outcome of a scan, independent of the output format.
type report struct {
	findings     []finding
	skipped      []skipEntry
	errs         []errEntry
	filesScanned int
	failOn       int
	showValues   bool
}

// failed reports whether the findings reach --fail-on.
func (r *report) failed() bool {
	return r.failOn > 0 && len(r.findings) >= r.failOn
}

func (r *report) exitCode() int {
	switch {
	case len(r.errs) > 0:
		return exitError
	case r.failed():
		return exitFindings
	default:
		return exitClean
	}
}

// filesWithFindings counts distinct paths that have at least one finding.
func (r *report) filesWithFindings() int {
	seen := map[string]bool{}
	for _, f := range r.findings {
		seen[f.Path] = true
	}
	return len(seen)
}

// target is one file (or standard input) to scan.
type target struct {
	path   string // display path
	osPath string // path for os.Open; empty for stdin
	stdin  bool
}

type scanner struct {
	engine    *analyzer.AnalyzerEngine
	opts      options
	stdin     io.Reader
	entitySet map[string]bool // nil means every entity
}

func newScanner(engine *analyzer.AnalyzerEngine, opts options, stdin io.Reader) *scanner {
	s := &scanner{engine: engine, opts: opts, stdin: stdin}
	if len(opts.entities) > 0 {
		s.entitySet = make(map[string]bool, len(opts.entities))
		for _, e := range opts.entities {
			s.entitySet[e] = true
		}
	}
	return s
}

// scan collects the targets under paths, analyzes them in parallel and
// returns the report. Findings, skips and errors are sorted by path, so
// the output is deterministic.
func (s *scanner) scan(ctx context.Context, paths []string) *report {
	rep := &report{failOn: s.opts.failOn, showValues: s.opts.showValues}
	targets := s.collect(paths, rep)

	type result struct {
		findings []finding
		skip     *skipEntry
		err      error
	}
	results := make([]result, len(targets))
	workers := runtime.GOMAXPROCS(0)
	if workers > len(targets) {
		workers = len(targets)
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f, sk, err := s.scanTarget(ctx, targets[i])
				results[i] = result{f, sk, err}
			}
		}()
	}
	for i := range targets {
		next <- i
	}
	close(next)
	wg.Wait()

	for i, r := range results {
		switch {
		case r.err != nil:
			rep.errs = append(rep.errs, errEntry{Path: targets[i].path, Err: r.err})
		case r.skip != nil:
			rep.skipped = append(rep.skipped, *r.skip)
		default:
			rep.filesScanned++
			rep.findings = append(rep.findings, r.findings...)
		}
	}
	sort.SliceStable(rep.findings, func(i, j int) bool {
		a, b := rep.findings[i], rep.findings[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.StartByte < b.StartByte
	})
	sort.SliceStable(rep.skipped, func(i, j int) bool { return rep.skipped[i].Path < rep.skipped[j].Path })
	sort.SliceStable(rep.errs, func(i, j int) bool { return rep.errs[i].Path < rep.errs[j].Path })
	return rep
}

// collect expands the command-line paths into scan targets. Walk-time
// problems (unreadable directories, symlinks, special files) land in rep.
//
// Exclusion rules: --exclude patterns apply to every file and directory
// found while walking and to files named on the command line, but never to
// a directory named on the command line (so "--exclude '.*' ." still scans
// "."). VCS directories are skipped only while walking.
func (s *scanner) collect(paths []string, rep *report) []target {
	var targets []target
	seen := map[string]bool{}
	add := func(t target) {
		key := t.osPath
		if t.stdin {
			key = "\x00stdin"
		}
		if seen[key] {
			return
		}
		seen[key] = true
		targets = append(targets, t)
	}

	for _, arg := range paths {
		if arg == "-" {
			add(target{path: stdinPath, stdin: true})
			continue
		}
		clean := filepath.Clean(arg)
		info, err := os.Stat(clean)
		if err != nil {
			rep.errs = append(rep.errs, errEntry{Path: clean, Err: err})
			continue
		}
		if !info.IsDir() {
			if s.excluded(clean) {
				continue
			}
			add(target{path: clean, osPath: clean})
			continue
		}
		walkErr := filepath.WalkDir(clean, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				rep.errs = append(rep.errs, errEntry{Path: p, Err: err})
				if d != nil && d.IsDir() && p != clean {
					return fs.SkipDir
				}
				return nil
			}
			if p == clean {
				return nil
			}
			if d.IsDir() {
				if vcsDirs[d.Name()] || s.excluded(p) {
					return fs.SkipDir
				}
				return nil
			}
			if s.excluded(p) {
				return nil
			}
			if !d.Type().IsRegular() {
				// Symlinks are not followed (they can point outside the
				// tree or loop); devices, sockets and pipes have no
				// stable content.
				rep.skipped = append(rep.skipped, skipEntry{Path: p, Reason: skipNotRegular, Size: -1})
				return nil
			}
			add(target{path: p, osPath: p})
			return nil
		})
		if walkErr != nil {
			rep.errs = append(rep.errs, errEntry{Path: clean, Err: walkErr})
		}
	}
	sort.SliceStable(targets, func(i, j int) bool {
		if targets[i].stdin != targets[j].stdin {
			return !targets[i].stdin // stdin last
		}
		return targets[i].path < targets[j].path
	})
	return targets
}

// excluded reports whether p matches an --exclude pattern, against either
// its base name or its slash-separated path.
func (s *scanner) excluded(p string) bool {
	if len(s.opts.exclude) == 0 {
		return false
	}
	base := filepath.Base(p)
	slash := filepath.ToSlash(p)
	for _, pat := range s.opts.exclude {
		if ok, _ := filepath.Match(pat, base); ok {
			return true
		}
		if ok, _ := filepath.Match(filepath.ToSlash(pat), slash); ok {
			return true
		}
	}
	return false
}

// scanTarget reads one target and analyzes it. It returns either findings,
// a skip, or an error.
func (s *scanner) scanTarget(ctx context.Context, t target) ([]finding, *skipEntry, error) {
	data, skip, err := s.read(t)
	if err != nil || skip != nil {
		return nil, skip, err
	}
	if isBinary(data) {
		return nil, &skipEntry{Path: t.path, Reason: skipBinary, Size: int64(len(data))}, nil
	}
	text := string(data)
	results, err := s.analyze(ctx, text)
	if err != nil {
		return nil, nil, err
	}
	idx := newLineIndex(text)
	out := make([]finding, 0, len(results))
	for _, r := range results {
		if r.Start < 0 || r.End > len(text) || r.Start >= r.End {
			// A recognizer bug. Fail the file loudly instead of dropping
			// the finding: a silently dropped finding would let the gate
			// pass.
			return nil, nil, fmt.Errorf("recognizer %s returned an invalid span [%d,%d) for a %d-byte file",
				r.RecognizerName, r.Start, r.End, len(text))
		}
		line, col := idx.position(r.Start)
		endLine, endCol := idx.endPosition(r.End)
		f := finding{
			Path:       t.path,
			Line:       line,
			Column:     col,
			EndLine:    endLine,
			EndColumn:  endCol,
			StartByte:  r.Start,
			EndByte:    r.End,
			EntityType: r.EntityType,
			Score:      r.Score,
			Recognizer: r.RecognizerName,
		}
		if s.opts.showValues {
			f.Value = text[r.Start:r.End]
		}
		out = append(out, f)
	}
	return out, nil, nil
}

// read returns the target's bytes, or a skip when it is over
// --max-file-bytes. Regular files are checked by size before reading;
// everything else is read through a limit, so a pipe or /dev/zero cannot
// exhaust memory.
func (s *scanner) read(t target) ([]byte, *skipEntry, error) {
	limit := s.opts.maxFileBytes
	var r io.Reader
	size := int64(-1)
	if t.stdin {
		r = s.stdin
	} else {
		f, err := os.Open(t.osPath)
		if err != nil {
			return nil, nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, nil, err
		}
		if info.IsDir() {
			return nil, nil, errors.New("is a directory")
		}
		if info.Mode().IsRegular() {
			size = info.Size()
			if size > limit {
				// Sniff the head so a large binary (an image, a model)
				// is skipped quietly as binary, and only large text
				// files get the too_large warning.
				head := make([]byte, binarySniffBytes)
				n, err := io.ReadFull(f, head)
				if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
					return nil, nil, err
				}
				if isBinary(head[:n]) {
					return nil, &skipEntry{Path: t.path, Reason: skipBinary, Size: size}, nil
				}
				return nil, &skipEntry{Path: t.path, Reason: skipTooLarge, Size: size, Limit: limit}, nil
			}
		}
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > limit {
		// The file grew since Stat, or it is not a regular file.
		return nil, &skipEntry{Path: t.path, Reason: skipTooLarge, Size: size, Limit: limit}, nil
	}
	return data, nil, nil
}

// analyze runs the engine once per --language, keeps only the requested
// entity types, then resolves overlaps once over the merged set.
//
// Conflict resolution runs here, after the entity filter, and not inside
// Analyze: if it ran first, a finding of an unrequested type could win an
// overlap and then be filtered out, taking the requested finding with it.
func (s *scanner) analyze(ctx context.Context, text string) ([]analyzer.RecognizerResult, error) {
	var all []analyzer.RecognizerResult
	for _, lang := range s.opts.languages {
		res, err := s.engine.Analyze(ctx, text, analyzer.AnalysisConfig{
			Language:        lang,
			Entities:        s.opts.entities,
			ScoreThreshold:  s.opts.threshold,
			RemoveConflicts: false,
			DisableNER:      true,
			AllowList:       s.opts.allow,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, res...)
	}
	if s.entitySet != nil {
		kept := all[:0]
		for _, r := range all {
			if s.entitySet[r.EntityType] {
				kept = append(kept, r)
			}
		}
		all = kept
	}
	return analyzer.RemoveConflicts(all), nil
}

// isBinary applies git's rule: a NUL byte in the first binarySniffBytes.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binarySniffBytes)], 0) >= 0
}
