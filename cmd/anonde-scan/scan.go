package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/anonde-io/anonde/analyzer"
)

// binarySniffBytes is git's binary heuristic (FIRST_FEW_BYTES in xdiff-interface.c).
const binarySniffBytes = 8000

const stdinPath = "stdin"

// vcsDirs are skipped while walking.
var vcsDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// Skip reasons as they appear in the JSON report.
const (
	skipBinary     = "binary"
	skipTooLarge   = "too_large"
	skipNotRegular = "not_regular"
)

// finding is one PII match. Line and column are 1-based code points, EndColumn
// is exclusive; StartByte and EndByte are file byte offsets.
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
	// Value is only filled with --show-values, so no writer can leak it.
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

type report struct {
	findings     []finding
	skipped      []skipEntry
	errs         []errEntry
	filesScanned int
	failOn       int
	showValues   bool
}

func (r *report) failed() bool {
	return r.failOn > 0 && len(r.findings) >= r.failOn
}

func (r *report) tooLarge() int {
	n := 0
	for _, s := range r.skipped {
		if s.Reason == skipTooLarge {
			n++
		}
	}
	return n
}

// unscanned counts errors plus too-large text files; an unscanned file may hold
// PII, so it must not let the gate pass.
func (r *report) unscanned() int {
	return len(r.errs) + r.tooLarge()
}

func (r *report) exitCode() int {
	switch {
	case r.unscanned() > 0:
		return exitError
	case r.failed():
		return exitFindings
	default:
		return exitClean
	}
}

func (r *report) filesWithFindings() int {
	seen := map[string]bool{}
	for _, f := range r.findings {
		seen[f.Path] = true
	}
	return len(seen)
}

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
	allowSet  map[string]bool // trimmed, lower-cased --allow values
	cwd       string          // working directory; empty if unknown
}

func newScanner(engine *analyzer.AnalyzerEngine, opts options, stdin io.Reader) *scanner {
	s := &scanner{engine: guardEngine(engine), opts: opts, stdin: stdin, allowSet: map[string]bool{}}
	s.cwd, _ = os.Getwd()
	for _, a := range opts.allow {
		s.allowSet[strings.ToLower(strings.TrimSpace(a))] = true
	}
	if len(opts.entities) > 0 {
		s.entitySet = make(map[string]bool, len(opts.entities))
		for _, e := range opts.entities {
			s.entitySet[e] = true
		}
	}
	return s
}

// scan analyzes the targets under paths in parallel; results are sorted by path.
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

// collect expands command-line paths into targets; walk problems land in rep.
//
// --exclude applies to everything found while walking, and to files named on the
// command line plus their parent directories below the working directory (xargs
// input). It never applies to a directory named on the command line, so
// "--exclude '.*' ." still scans ".". VCS directories are skipped only while walking.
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
			if s.excludedFile(clean) {
				continue
			}
			add(target{path: clean, osPath: clean})
			continue
		}
		// WalkDir does not follow a symlinked root; a trailing separator makes
		// the OS resolve it.
		root := clean
		if li, err := os.Lstat(clean); err == nil && li.Mode()&fs.ModeSymlink != 0 {
			root = clean + string(filepath.Separator)
		}
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				rep.errs = append(rep.errs, errEntry{Path: p, Err: err})
				if d != nil && d.IsDir() && p != root {
					return fs.SkipDir
				}
				return nil
			}
			if p == root {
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
				// Symlinks can leave the tree or loop; devices and pipes have no stable content.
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
			return !targets[i].stdin
		}
		return targets[i].path < targets[j].path
	})
	return targets
}

// excluded reports whether p matches an --exclude pattern by base name or slash path.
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

// excludedFile reports whether a command-line file, or a parent directory of it
// below the working directory, matches an --exclude pattern. The working
// directory and the ones above it never match, so where a repository is checked
// out cannot exclude its files; a file outside the working directory is matched
// by itself only.
func (s *scanner) excludedFile(p string) bool {
	if s.excluded(p) {
		return true
	}
	root := "."
	if filepath.IsAbs(p) {
		root = s.cwd
	}
	rel, err := filepath.Rel(root, p)
	if root == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	for dir := filepath.Dir(p); dir != root && dir != "."; dir = filepath.Dir(dir) {
		if s.excluded(dir) {
			return true
		}
	}
	return false
}

// scanTarget reads and analyzes one target, returning findings, a skip, or an error.
func (s *scanner) scanTarget(ctx context.Context, t target) ([]finding, *skipEntry, error) {
	data, skip, err := s.read(t)
	if err != nil || skip != nil {
		return nil, skip, err
	}
	src, ok := decodeSource(data)
	if !ok {
		return nil, &skipEntry{Path: t.path, Reason: skipBinary, Size: int64(len(data))}, nil
	}
	text := src.text
	// Analyze past a leading BOM (the normalizer strips U+FEFF and would then run
	// an extra pass), then shift spans back so offsets cover the whole text.
	bom := 0
	if strings.HasPrefix(text, utf8BOM) {
		bom = len(utf8BOM)
	}
	results, err := s.analyze(ctx, text[bom:])
	if err != nil {
		return nil, nil, err
	}
	for i := range results {
		results[i].Start += bom
		results[i].End += bom
	}
	// Sorted, non-overlapping results keep the line index cursor linear.
	idx := newLineIndex(text)
	out := make([]finding, 0, len(results))
	for _, r := range results {
		line, col := idx.position(r.Start)
		endLine, endCol := idx.endPosition(r.End)
		f := finding{
			Path:       t.path,
			Line:       line,
			Column:     col,
			EndLine:    endLine,
			EndColumn:  endCol,
			StartByte:  src.fileOffset(r.Start),
			EndByte:    src.fileOffset(r.End),
			EntityType: r.EntityType,
			Score:      r.Score,
			Recognizer: r.RecognizerName,
		}
		if s.opts.showValues {
			f.Value = src.value(r.Start, r.End)
		}
		out = append(out, f)
	}
	return out, nil, nil
}

// read returns the target's bytes, or a skip when over --max-file-bytes.
// Non-regular files are read through a limit so /dev/zero cannot exhaust memory.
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
				// Sniff the head so a large binary is skipped as binary, not too_large.
				head := make([]byte, binarySniffBytes)
				n, err := io.ReadFull(f, head)
				if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
					return nil, nil, err
				}
				if isBinaryHead(head[:n]) {
					return nil, &skipEntry{Path: t.path, Reason: skipBinary, Size: size}, nil
				}
				return nil, &skipEntry{Path: t.path, Reason: skipTooLarge, Size: size, Limit: limit}, nil
			}
		}
		r = f
	}
	// Read one byte past the limit to detect "over"; guard the MaxInt64 overflow.
	n := limit
	if n < math.MaxInt64 {
		n++
	}
	data, err := io.ReadAll(io.LimitReader(r, n))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > limit {
		// Grew since Stat, or not a regular file.
		return nil, &skipEntry{Path: t.path, Reason: skipTooLarge, Size: size, Limit: limit}, nil
	}
	return data, nil, nil
}

// analyze runs the engine per --language, filters by entity, validates spans and
// applies --allow, then resolves overlaps once over the merged set.
//
// Overlaps resolve after filtering so a dropped finding cannot win and take the
// reportable one with it. --allow is applied here, not via AnalysisConfig.AllowList,
// because the engine's allow pass silently drops out-of-range spans the span check must see.
func (s *scanner) analyze(ctx context.Context, text string) ([]analyzer.RecognizerResult, error) {
	fails := &recognizerFailures{}
	ctx = context.WithValue(ctx, failuresKey{}, fails)
	var all []analyzer.RecognizerResult
	for _, lang := range s.opts.languages {
		res, err := s.engine.Analyze(ctx, text, analyzer.AnalysisConfig{
			Language:        lang,
			Entities:        s.opts.entities,
			ScoreThreshold:  s.opts.threshold,
			RemoveConflicts: false,
			DisableNER:      true,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, res...)
	}
	if err := fails.err(); err != nil {
		return nil, err
	}
	kept := all[:0]
	for _, r := range all {
		if s.entitySet != nil && !s.entitySet[r.EntityType] {
			continue
		}
		if r.Start < 0 || r.End > len(text) || r.Start >= r.End {
			// A recognizer bug: fail the file loudly, since a dropped finding
			// would let the gate pass.
			return nil, fmt.Errorf("recognizer %s returned an invalid span [%d,%d) for a %d-byte text",
				r.RecognizerName, r.Start, r.End, len(text))
		}
		if s.allowSet[strings.ToLower(strings.TrimSpace(text[r.Start:r.End]))] {
			continue
		}
		kept = append(kept, r)
	}
	all = kept
	// The text-aware resolver drops stretches with no letter or digit.
	return analyzer.RemoveConflictsInText(text, all), nil
}
