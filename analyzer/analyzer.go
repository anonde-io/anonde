package analyzer

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/textscan"
)

// ansiEscapeRE matches ANSI SGR / CSI sequences that real-world log
// pipelines insert into text for coloring and cursor control. Examples:
//
//	\x1b[31m   set foreground red
//	\x1b[0m    reset
//	\x1b[1;33m bold yellow
//
// We strip these in-place before dispatching recognizers so a PII span
// like "26.03.2003" doesn't get split by an escape sequence into
// fragments no pattern can match. After recognizers run, finding
// offsets are translated back to the original text via an offset map.
var ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// stripANSI removes ANSI escape sequences from text and returns the
// cleaned text plus an offset map. The map is indexed by position in
// the cleaned text and yields the corresponding position in the
// original. For a stripped-text span [s, e) the original-text span is
// [offsetMap[s], offsetMap[e-1]+1).
//
// On text with no ANSI codes the result is a no-op: cleaned == text
// and offsetMap is identity. Cost on clean input is one regex scan
// per call.
func stripANSI(text string) (cleaned string, offsetMap []int) {
	matches := ansiEscapeRE.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	var b strings.Builder
	b.Grow(len(text))
	offsetMap = make([]int, 0, len(text))
	prev := 0
	for _, m := range matches {
		// Append text segment before the escape.
		segment := text[prev:m[0]]
		b.WriteString(segment)
		for i := prev; i < m[0]; i++ {
			offsetMap = append(offsetMap, i)
		}
		prev = m[1]
	}
	// Append the tail after the last escape.
	if prev < len(text) {
		b.WriteString(text[prev:])
		for i := prev; i < len(text); i++ {
			offsetMap = append(offsetMap, i)
		}
	}
	return b.String(), offsetMap
}

// translateFindings remaps Start/End offsets from cleaned-text space
// to original-text space using the offset map produced by stripANSI.
// A nil offsetMap is a no-op; used when stripANSI found no escapes.
func translateFindings(findings []RecognizerResult, offsetMap []int) []RecognizerResult {
	if offsetMap == nil {
		return findings
	}
	out := findings[:0]
	for _, r := range findings {
		if r.Start < 0 || r.End <= r.Start || r.End > len(offsetMap) {
			// Out-of-range finding (shouldn't happen but is defensive).
			continue
		}
		origStart := offsetMap[r.Start]
		origEnd := offsetMap[r.End-1] + 1
		r.Start = origStart
		r.End = origEnd
		out = append(out, r)
	}
	return out
}

// AnalysisConfig configures a single Analyze call.
type AnalysisConfig struct {
	// Language to use for recognizer filtering (e.g. "en"). Defaults to "en".
	Language string
	// Entities to detect. Empty means all supported entities.
	Entities []string
	// ScoreThreshold filters results below this score. Defaults to 0.
	ScoreThreshold float64
	// RemoveConflicts removes overlapping spans, keeping the best one.
	RemoveConflicts bool
	// DisableNER skips model-backed NER recognizers: both those whose name
	// ends in "NERRecognizer" (e.g. GLiNERRecognizer) AND the pool / ensemble
	// wrappers registered in nerRecognizerNames (GLiNERPool, GLiNERFlatPool)
	// whose Name() does NOT carry that suffix. Filtering uses the superset
	// predicate isModelBackedRecognizer, so pooled inference is skipped too and
	// disable_ner never silently runs an expensive neural pool.
	// Use when you want maximum throughput and don't need a neural model
	// loaded or called.
	//
	// Pattern-based PERSON / LOCATION / ORGANIZATION recognizers
	// (ENAnomalyRecognizer, DEAnomalyRecognizer, DEPlaceRecognizer, …) are
	// NOT gated by this flag; they're cheap regex / vocabulary work and
	// silently disabling them under DisableNER would drop substantial
	// recall on the patterns-only deployment path.
	DisableNER bool

	// AllowList drops findings whose matched substring (case-insensitive,
	// trimmed) equals any value here, and the findings inside those. Use to
	// suppress known false positives like fixture emails.
	AllowList []string
	allow     *allowTerms // AllowList prepared by PrepareAllowList
	// DenyList forces DENY_LIST findings (score 1.0) for the given strings
	// even if no recognizer fired. Matching is case-insensitive and by
	// substring; overlapping or touching hits merge. A term also on AllowList
	// is not matched. Use sparingly, for code-names and brand strings.
	DenyList []string

	// ContextEnhancement overrides defaults for the context-keyword score
	// boost. Zero values fall back to DefaultContextEnhancement().
	ContextEnhancement ContextEnhancement

	// DisableContextEnhancement turns off the context boost entirely.
	DisableContextEnhancement bool

	// DisableTextNormalization turns off zero-width and full-width character
	// normalization, and the no-break spaces pattern recognizers read as
	// spaces (normalize.go). Findings always carry caller offsets.
	DisableTextNormalization bool
}

// AnalyzerEngine detects PII entities in text.
type AnalyzerEngine struct {
	Registry *RecognizerRegistry

	// metrics records per-finding and per-conflict observations. Nil
	// is safe; the analyzer treats it as a no-op. Set via
	// SetMetrics(r) from cmd/anonde wiring after the engine is built;
	// it's separate from the constructor because the constructor sees
	// fan-out through many helper functions (DefaultAnalyzerEngine,
	// DefaultAnalyzerEngineWithGLiNERConfig, etc.) and a SetMetrics
	// hook keeps that fan-out unchanged.
	metrics metrics.Recorder
}

// SetMetrics attaches a metrics Recorder for per-finding and
// per-conflict instrumentation. Pass metrics.NewNoop() to explicitly
// disable, or just don't call this; nil and noop behave identically.
// Safe to call once at boot; not goroutine-safe to reassign at
// runtime (no use case for that yet).
func (e *AnalyzerEngine) SetMetrics(r metrics.Recorder) {
	e.metrics = r
}

// recorder returns the analyzer's Recorder, never nil.
func (e *AnalyzerEngine) recorder() metrics.Recorder {
	if e.metrics == nil {
		return metrics.NewNoop()
	}
	return e.metrics
}

// conflictKind buckets a RecognizerResult into one of the two
// metric labels for anonde_conflicts_resolved_total: "ner" for
// findings produced by a model-backed recognizer, "pattern" for
// everything else (regex, checksum, vocabulary). Keeps the conflict
// metric's cardinality at 2×2; the alternative of labelling by
// recognizer name would explode to 70×70.
func conflictKind(r RecognizerResult) string {
	if isNERRecognizer(r) {
		return "ner"
	}
	return "pattern"
}

// isNERBasedRecognizer returns true for recognizers that depend on a
// neural model (ONNX / LLM). The patterns-only mode of the engine skips
// these to avoid loading models or making external calls.
//
// Identified by name suffix, not by the entity types emitted; regex
// and lookup-based recognizers also emit PERSON / LOCATION /
// ORGANIZATION (DEAnomalyRecognizer, DEPlaceRecognizer, the German org
// pattern recognizer, …) and skipping them in patterns-only mode would
// silently drop substantial recall. Naming convention: model-backed
// recognizers MUST have a name ending in "NERRecognizer".
func isNERBasedRecognizer(rec EntityRecognizer) bool {
	return strings.HasSuffix(rec.Name(), "NERRecognizer")
}

// isModelBackedRecognizer reports whether rec runs neural/model inference
// (GLiNER and its pool / ensemble wrappers). It's the superset of the
// DisableNER name-suffix check and the conflict-resolver's pool-name set,
// because a pool wrapper's Name() (e.g. "GLiNERPool") does NOT end in
// "NERRecognizer". These recognizers are few and carry their own internal
// concurrency, so Analyze keeps them on a dedicated goroutine each rather
// than having them compete for a slot in the bounded pattern-recognizer
// pool — a single slow inference must not stall the cheap regex passes.
func isModelBackedRecognizer(rec EntityRecognizer) bool {
	return isNERBasedRecognizer(rec) || nerRecognizerNames[rec.Name()]
}

// patternWorkerCount sizes the pattern-recognizer worker pool to
// min(GOMAXPROCS, n). Pattern recognizers are CPU-bound regex / vocabulary
// passes, so sizing to the number of schedulable CPUs keeps them running
// in parallel while capping the per-request goroutine count at O(CPUs)
// instead of O(recognizers). Returns 0 for n <= 0 (no work, no workers).
func patternWorkerCount(n int) int {
	if n < 1 {
		return 0
	}
	w := runtime.GOMAXPROCS(0)
	if w < 1 {
		w = 1
	}
	if w > n {
		w = n
	}
	return w
}

// NewAnalyzerEngine returns an engine backed by the given registry.
func NewAnalyzerEngine(registry *RecognizerRegistry) *AnalyzerEngine {
	return &AnalyzerEngine{Registry: registry}
}

// Analyze runs all applicable recognizers against text and returns deduplicated results.
//
// Pipeline order (matching Presidio's AnalyzerEngine):
//  0. Strip ANSI escapes, then normalize zero-width / full-width characters
//     (unless DisableTextNormalization). Pattern recognizers also read a
//     no-break space between digits as a space; NER does not.
//  1. Filter recognizers by language and (optional) requested entity set.
//  2. Skip NER recognizers when DisableNER is set.
//  3. Dispatch surviving recognizers concurrently. When normalization changed
//     the text, pattern recognizers also run on the un-normalized text.
//  4. Merge results.
//  5. Apply context-keyword score boost (so a weak pattern hit can clear a
//     score threshold when "phone:" / "ssn:" / etc. appears nearby).
//  6. Apply AllowList (drop false positives) and DenyList (forced findings).
//  7. Filter below ScoreThreshold.
//  8. Resolve span conflicts (keep highest score, then longest).
//  9. Map offsets back to the caller's text. If normalization changed the
//     text, a shadow pass first adds back what the un-normalized findings
//     cover and the result does not.
func (e *AnalyzerEngine) Analyze(ctx context.Context, text string, cfg AnalysisConfig) ([]RecognizerResult, error) {
	if cfg.Language == "" {
		cfg.Language = "en"
	}

	// Strip ANSI escape sequences before recognizers run, so log-style
	// inputs with embedded color codes are processed as plain text.
	// findings emitted by recognizers reference positions in cleanText,
	// translated back to the original at the end of the pipeline before
	// returning to the caller. On plain text with no escapes this is a
	// zero-cost no-op (offsetMap == nil).
	originalText := text
	cleanText, offsetMap := stripANSI(text)

	// Normalize zero-width and full-width characters (normalize.go). Offsets
	// map back normalized -> cleanText -> original. List entries are
	// normalized too (normalizeTerms); the shadow pass uses them as given.
	norm := identityNormalization(cleanText)
	pat := norm // the pattern recognizers' text (patternText), over norm.text
	allow := cfg.allow
	if allow == nil {
		allow = newAllowTerms(cfg.AllowList)
	}
	denyList, allowList, allowSet := cfg.DenyList, allow.raw, allow.rawSet
	if !cfg.DisableTextNormalization {
		norm = normalizeText(cleanText)
		pat = patternText(norm.text)
		denyList, allowList, allowSet = normalizeTerms(denyList), allow.normalized, allow.normalizedSet
	}
	text = norm.text
	// rawPass: pattern recognizers also run on cleanText, for the shadow pass.
	rawPass := norm.changed || pat.changed

	candidates := e.Registry.GetByLanguage(cfg.Language)

	if cfg.DisableNER {
		filtered := candidates[:0:0]
		for _, rec := range candidates {
			// isModelBackedRecognizer (not the narrow isNERBasedRecognizer
			// suffix check) so pool / ensemble wrappers whose Name() does NOT
			// end in "NERRecognizer" (GLiNERPool, GLiNERFlatPool) are skipped
			// too. It is a strict superset — isNERBasedRecognizer(rec) ||
			// nerRecognizerNames[rec.Name()] — so this only ADDS skips and can
			// never drop a legitimate pattern recognizer.
			if isModelBackedRecognizer(rec) {
				continue
			}
			filtered = append(filtered, rec)
		}
		candidates = filtered
	}

	if len(cfg.Entities) > 0 {
		entitySet := make(map[string]struct{}, len(cfg.Entities))
		for _, en := range cfg.Entities {
			entitySet[strings.ToUpper(en)] = struct{}{}
		}
		filtered := candidates[:0]
		for _, rec := range candidates {
			for _, se := range rec.SupportedEntities() {
				if _, ok := entitySet[se]; ok {
					filtered = append(filtered, rec)
					break
				}
			}
		}
		candidates = filtered
	}

	type partial struct {
		results     []RecognizerResult
		err         error
		modelBacked bool // came from a NER/model recognizer (fail-closed on error)
		// srcResults: pattern findings on the un-normalized text (cleanText
		// offsets), for the shadow pass.
		srcResults []RecognizerResult
	}

	// `ch` is buffered to the full candidate count so every recognizer can
	// deposit exactly one partial without blocking, even a laggard that
	// finishes after a ctx-cancelled harvest has already returned.
	ch := make(chan partial, len(candidates))
	var wg sync.WaitGroup

	// runOne executes a single recognizer and sends exactly one partial:
	// a results partial on success, or an error partial if it panics.
	// The recover is defensive; a misbehaving recognizer (notably upstream
	// model bindings) must surface as a normal error, not crash the batch
	// or the worker running it. Exactly-one-send keeps the send count equal
	// to len(candidates), which is what makes the buffer sizing above sound.
	// modelBacked is tagged on every partial so the harvest can fail closed
	// on a NER failure instead of silently degrading to patterns-only.
	runOne := func(r EntityRecognizer) {
		ner := isModelBackedRecognizer(r)
		defer func() {
			if rec := recover(); rec != nil {
				ch <- partial{err: fmt.Errorf("recognizer %s panicked: %v", r.Name(), rec), modelBacked: ner}
			}
		}()
		// NER reads text; pattern recognizers read pat.text, which is text
		// when there is no raw pass.
		if !rawPass || ner {
			res, err := r.Analyze(ctx, text, cfg.Entities, cfg.Language)
			ch <- partial{results: res, err: err, modelBacked: ner}
			return
		}
		// Removing a zero-width space can glue a label to an ID
		// ("IBAN\u200BDE…" -> "IBANDE…") and defeat a \b anchor, so pattern
		// recognizers also run on the un-normalized text for the shadow pass.
		// Model-backed ones do not (cost).
		// A panic on the normalized text becomes an error so that pass can
		// still stand in.
		res, err := analyzeRecovering(ctx, r, pat.text, cfg)
		srcRes, srcOK := analyzeSourcePass(ctx, r, cleanText, cfg)
		if err != nil && srcOK {
			// Only the normalized pass failed: keep the un-normalized findings.
			log.Printf("analyzer: pattern recognizer %s error on normalized text (tolerated, un-normalized findings kept): %v", r.Name(), err)
			res, err = nil, nil
		}
		ch <- partial{results: res, err: err, modelBacked: ner, srcResults: srcRes}
	}

	// Split the fan-out. Model-backed recognizers (GLiNER and its pool /
	// ensemble wrappers) are few and already run their own internal
	// concurrency, so each keeps a dedicated goroutine — that path is left
	// exactly as it was. The many CPU-bound pattern recognizers are
	// dispatched across a fixed worker pool, so per-request goroutine count
	// is bounded by CPU count instead of growing one-per-recognizer. This
	// stops live goroutines from scaling as requests × recognizers under
	// concurrency, without serialising the recognizers or changing results.
	patternRecs := candidates[:0:0]
	for _, rec := range candidates {
		if isModelBackedRecognizer(rec) {
			wg.Add(1)
			go func(r EntityRecognizer) {
				defer wg.Done()
				runOne(r)
			}(rec)
			continue
		}
		patternRecs = append(patternRecs, rec)
	}

	// Bounded worker pool for the pattern recognizers. Each worker pulls
	// the next recognizer via an atomic index and runs it to completion;
	// results land on the same buffered `ch` in completion order, so the
	// drain, the ctx-cancellation harvest, and the RemoveConflicts sort
	// downstream are all unchanged. Each index is claimed by exactly one
	// worker, so every recognizer's Analyze runs exactly once on exactly
	// one goroutine — no shared per-recognizer state is touched
	// concurrently.
	if len(patternRecs) > 0 {
		workers := patternWorkerCount(len(patternRecs))
		var nextIdx atomic.Int64
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for {
					i := int(nextIdx.Add(1)) - 1
					if i >= len(patternRecs) {
						return
					}
					runOne(patternRecs[i])
				}
			}()
		}
	}
	// Wait-or-cancel: spawn a sentinel goroutine that closes `done`
	// once every recognizer has returned. If `ctx` fires first we stop
	// blocking and harvest whatever results landed on the buffered
	// channel; partial coverage is still useful (the bench scores
	// per-recognizer leaks, and an HTTP caller that just timed out
	// would rather have something than nothing).
	//
	// Recognizers SHOULD honour ctx in their inner loops (GLiNER chunk
	// loop, etc.); the select-on-ctx here is the bounded
	// guard against the ones that don't; a single hung recognizer
	// would otherwise stall the whole pipeline forever.
	//
	// Note: `ch` is buffered to len(candidates), so the laggard
	// goroutines can still send their result after we've returned and
	// will not leak; they exit on their own.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	var ctxErr error
	select {
	case <-done:
		close(ch)
	case <-ctx.Done():
		ctxErr = ctx.Err()
		log.Printf("analyzer: ctx cancelled before all recognizers returned (%v); harvesting partial results", ctxErr)
		// Do NOT close ch; slow goroutines still hold a send token
		// and would panic on send-to-closed. Drain non-blocking by
		// switching to a different receive pattern below.
	}

	// Failure handling splits by recognizer kind:
	//   * A pattern recognizer error is tolerated — one flaky regex pass must
	//     not erase the findings the others produced. These surface only if
	//     EVERY recognizer failed.
	//   * A model-backed (NER) recognizer error FAILS CLOSED — patterns cover
	//     none of PERSON/ORG/LOC, so degrading to patterns-only would silently
	//     leak exactly the entities NER exists to catch. A configured NER
	//     backend that errors must fail the request, never return quietly.
	var (
		all     []RecognizerResult
		srcAll  []RecognizerResult // shadow findings on cleanText
		nerAll  []RecognizerResult // model-backed findings, for the shadow pass
		errs    []error
		nerErrs []error
		okCount int
	)
	recordPartial := func(p partial) {
		if p.err != nil {
			if p.modelBacked {
				log.Printf("analyzer: NER recognizer failed (failing closed): %v", p.err)
				nerErrs = append(nerErrs, p.err)
				return
			}
			log.Printf("analyzer: pattern recognizer error (tolerated): %v", p.err)
			errs = append(errs, p.err)
			return
		}
		okCount++
		n := len(all)
		all = append(all, p.results...)
		if !p.modelBacked && pat.changed {
			// Pattern text -> text offsets, in place on the appended tail.
			all = append(all[:n], pat.findingsToSource(all[n:])...)
		}
		srcAll = append(srcAll, p.srcResults...)
		if p.modelBacked && rawPass {
			nerAll = append(nerAll, p.results...)
		}
	}
	// Two drain modes:
	//   * ctxErr == nil: `ch` is closed; classic range drains all results.
	//   * ctxErr != nil: `ch` is NOT closed (slow goroutines may still
	//     send later); non-blocking drain collects whatever is in the
	//     buffer right now and bails.
	if ctxErr == nil {
		for p := range ch {
			recordPartial(p)
		}
	} else {
	drain:
		for {
			select {
			case p := <-ch:
				recordPartial(p)
			default:
				break drain
			}
		}
	}
	// Fail closed on any NER failure: a configured model backend that errored
	// means PERSON/ORG/LOC coverage is missing, and returning the successful
	// pattern findings anyway would silently leak. This is the runtime guard
	// behind the boot-time NER verification (ner_verify.go).
	if len(nerErrs) > 0 {
		return nil, fmt.Errorf("NER recognizer failed, refusing patterns-only result: %w", nerErrs[0])
	}
	if okCount == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("all recognizers failed: %v", errs[0])
	}
	// If ctx is cancelled and we have nothing to show, surface the ctx
	// error so the caller can distinguish "no PII" from "we gave up".
	if ctxErr != nil && okCount == 0 {
		return nil, ctxErr
	}

	// Steps 5 to 8 on the normalized text. The callback feeds
	// anonde_conflicts_resolved_total{winner_kind, loser_kind}.
	rec := e.recorder()
	conflictCB := func(winner, loser RecognizerResult) {
		rec.ConflictResolved(conflictKind(winner), conflictKind(loser))
	}
	all, allowedHits := refineFindings(text, all, candidates, cfg, denyList, allowList, allowSet, nil, conflictCB)

	// 9a. Normalized text -> cleanText.
	all = norm.findingsToSource(all)

	// Shadow pass: un-normalized pattern findings, plus NER findings mapped to
	// cleanText, go through steps 5 to 8 (raw lists, no metrics) and what they
	// cover that the result lacks is added back, so normalization can only add
	// coverage. NER joins so a pattern matching only after normalization
	// cannot evict an NER span unrestored. Findings inside a value the main
	// pass allowed are dropped, so a raw surface cannot bring it back.
	if rawPass {
		srcAll = append(clampSpans(cleanText, srcAll), norm.findingsToSource(nerAll)...)
		shadow, _ := refineFindings(cleanText, srcAll, candidates, cfg, cfg.DenyList, allow.raw, allow.rawSet, norm.findingsToSource(allowedHits), nil)
		all = backfillFindings(cleanText, all, shadow, cfg.RemoveConflicts)
	}

	// Metrics over the surviving set, so they match what the anonymizer
	// tokenizes.
	for _, r := range all {
		rec.EntityDetected(r.EntityType, r.RecognizerName, r.Score)
	}

	// 9b. cleanText -> original input. Must be last so downstream consumers
	// see positions in the caller's text.
	_ = originalText // retained for clarity; the caller owns the slice.
	all = translateFindings(all, offsetMap)

	return all, nil
}

// refineFindings applies pipeline steps 5 to 8 to findings on text. Findings
// inside a span of allowedSpans are dropped with the allow-listed ones, which
// it also returns.
func refineFindings(text string, all []RecognizerResult, candidates []EntityRecognizer, cfg AnalysisConfig, denyList, allowList []string, allowSet map[string]struct{}, allowedSpans []RecognizerResult, conflictCB func(winner, loser RecognizerResult)) (kept, allowed []RecognizerResult) {
	// 5. Context-keyword score enhancement.
	if !cfg.DisableContextEnhancement && len(all) > 0 {
		ctxCfg := cfg.ContextEnhancement
		if ctxCfg.WindowChars == 0 && ctxCfg.Boost == 0 {
			ctxCfg = DefaultContextEnhancement()
		}
		keywords := CollectContextKeywords(candidates)
		all = EnhanceWithContext(text, all, keywords, ctxCfg)
	}

	// 6. AllowList, then DenyList. The deny scan skips terms that are also
	// allowed, so a term on both lists is not redacted.
	if (len(allowSet) > 0 || len(allowedSpans) > 0) && len(all) > 0 {
		all, allowed = applyAllowList(text, all, allowSet, allowedSpans)
	}
	if len(denyList) > 0 {
		all = append(all, scanDenyList(text, denyList, allowList)...)
	}

	// 7. ScoreThreshold filter.
	if cfg.ScoreThreshold > 0 {
		filtered := all[:0]
		for _, r := range all {
			if r.Score >= cfg.ScoreThreshold {
				filtered = append(filtered, r)
			}
		}
		all = filtered
	}

	// 8. Conflict resolution. The text-aware resolver drops leftover stretches
	// with nothing to hide, so a lone "\n" is not tokenized.
	if cfg.RemoveConflicts {
		all = RemoveConflictsInTextWithCallback(text, all, conflictCB)
	} else {
		SortResults(all)
	}
	return all, allowed
}

// analyzeRecovering runs r on text and turns a panic into an error.
func analyzeRecovering(ctx context.Context, r EntityRecognizer, text string, cfg AnalysisConfig) (out []RecognizerResult, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			out, err = nil, fmt.Errorf("recognizer %s panicked: %v", r.Name(), rec)
		}
	}()
	return r.Analyze(ctx, text, cfg.Entities, cfg.Language)
}

// analyzeSourcePass runs a pattern recognizer on the un-normalized text. ok is
// false on failure, which must not discard its normalized-text findings.
func analyzeSourcePass(ctx context.Context, r EntityRecognizer, src string, cfg AnalysisConfig) ([]RecognizerResult, bool) {
	res, err := analyzeRecovering(ctx, r, src, cfg)
	if err != nil {
		log.Printf("analyzer: pattern recognizer %s error on un-normalized text (tolerated): %v", r.Name(), err)
		return nil, false
	}
	return res, true
}

// scanDenyList returns DENY_LIST findings (score 1.0) over every
// case-insensitive occurrence of a deny term; overlapping or touching hits
// merge into one finding. A term also on the allow list is skipped. No hit cap:
// a cap would leave later occurrences in clear text.
func scanDenyList(text string, deny, allow []string) []RecognizerResult {
	if text == "" || len(deny) == 0 {
		return nil
	}
	skip := make(map[string]struct{}, len(deny)+len(allow))
	for _, a := range allow {
		skip[strings.ToLower(strings.TrimSpace(a))] = struct{}{}
	}
	lower, m := lowerWithOffsets(text)
	var out []RecognizerResult
	emit := func(start, end int) {
		s, e := m.span(start, end)
		out = append(out, RecognizerResult{
			Start:          s,
			End:            e,
			Score:          1.0,
			EntityType:     "DENY_LIST",
			RecognizerName: "DenyListScanner",
		})
	}
	needles := 0
	for _, raw := range deny {
		needle := strings.ToLower(strings.TrimSpace(raw))
		if needle == "" {
			continue
		}
		if _, dup := skip[needle]; dup {
			continue // a duplicate, or also allowed
		}
		skip[needle] = struct{}{}
		needles++
		runStart, runEnd := -1, -1 // the current merged run, in lower offsets
		textscan.OverlapRuns(lower, needle, func(start, end int) bool {
			if runEnd >= start {
				runEnd = end // touches the run
				return true
			}
			if runEnd >= 0 {
				emit(runStart, runEnd)
			}
			runStart, runEnd = start, end
			return true
		})
		if runEnd >= 0 {
			emit(runStart, runEnd)
		}
	}
	if needles < 2 || len(out) < 2 {
		return out
	}
	// Runs of different terms can overlap or touch too.
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	merged := out[:1]
	for _, r := range out[1:] {
		last := &merged[len(merged)-1]
		if r.Start <= last.End {
			if r.End > last.End {
				last.End = r.End
			}
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

// lowerEdit maps bytes [dst, dst+dstLen) of a lower-cased copy to bytes
// [src, src+srcLen) of its source, where the lengths differ.
type lowerEdit struct{ dst, dstLen, src, srcLen int }

// lowerMap maps offsets in strings.ToLower(s) back to s. It lists only the
// length-changing runes, in order; nil is the identity.
type lowerMap []lowerEdit

// lowerChangesLength reports whether strings.ToLower(s) moves any byte offset,
// including via an invalid byte, which becomes the three-byte U+FFFD.
func lowerChangesLength(s string) bool {
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if utf8.RuneLen(unicode.ToLower(r)) != w {
			return true
		}
		i += w
	}
	return false
}

// lowerWithOffsets returns strings.ToLower(s) and the map back to s.
func lowerWithOffsets(s string) (string, lowerMap) {
	if !lowerChangesLength(s) {
		return strings.ToLower(s), nil
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	var m lowerMap
	for i := 0; i < len(s); {
		if c := s[i]; c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		d := b.Len()
		b.WriteRune(unicode.ToLower(r))
		if n := b.Len() - d; n != w {
			m = append(m, lowerEdit{dst: d, dstLen: n, src: i, srcLen: w})
		}
		i += w
	}
	return b.String(), m
}

// span maps [start, end) of the lower-cased copy to source bytes, widening an
// edge inside a changed rune to the whole rune.
func (m lowerMap) span(start, end int) (int, int) {
	return m.offset(start, false), m.offset(end-1, true)
}

// offset maps byte x of the lower-cased copy to the start of its source rune,
// or its end when past is set.
func (m lowerMap) offset(x int, past bool) int {
	i := sort.Search(len(m), func(k int) bool { return m[k].dst > x }) - 1
	src, dst := 0, 0 // the last position before x where both copies align
	if i >= 0 {
		e := m[i]
		if x < e.dst+e.dstLen {
			if past {
				return e.src + e.srcLen
			}
			return e.src
		}
		src, dst = e.src+e.srcLen, e.dst+e.dstLen
	}
	if past {
		return src + (x - dst) + 1
	}
	return src + (x - dst)
}

// PrepareAllowList normalizes AllowList once, for a config reused across many
// Analyze calls (one per JSON value or log line). Call it again after
// changing AllowList.
func (c *AnalysisConfig) PrepareAllowList() {
	c.allow = newAllowTerms(c.AllowList)
}

// allowTerms is AllowList as given (the shadow pass) and normalized like the
// text (normalizeTerms), each with its trimmed, lower-cased set.
type allowTerms struct {
	raw, normalized       []string
	rawSet, normalizedSet map[string]struct{}
}

func newAllowTerms(list []string) *allowTerms {
	t := &allowTerms{raw: list, normalized: normalizeTerms(list), rawSet: normalizeAllowList(list)}
	t.normalizedSet = normalizeAllowList(t.normalized)
	return t
}

func normalizeAllowList(allow []string) map[string]struct{} {
	set := make(map[string]struct{}, len(allow))
	for _, a := range allow {
		set[strings.ToLower(strings.TrimSpace(a))] = struct{}{}
	}
	return set
}

// applyAllowList drops findings whose matched substring (trimmed,
// case-insensitive) is allowed, and every finding inside one of those or of
// also: the text is declared safe, so a phone number inside an allowed IBAN is
// too. It returns the kept and the allowed findings.
func applyAllowList(text string, results []RecognizerResult, allowed map[string]struct{}, also []RecognizerResult) (kept, safe []RecognizerResult) {
	valid := results[:0]
	for _, r := range results {
		if r.Start < 0 || r.End > len(text) || r.Start > r.End {
			continue
		}
		valid = append(valid, r)
		if _, ok := allowed[strings.ToLower(strings.TrimSpace(text[r.Start:r.End]))]; ok {
			safe = append(safe, r)
		}
	}
	kept = valid[:0]
	for _, r := range valid {
		if !slices.ContainsFunc(safe, r.ContainedIn) && !slices.ContainsFunc(also, r.ContainedIn) {
			kept = append(kept, r)
		}
	}
	return kept, safe
}
