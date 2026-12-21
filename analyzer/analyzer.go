package analyzer

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/internal/metrics"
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
	// trimmed) equals any value here. Use to suppress known false positives
	// like fixture emails.
	AllowList []string
	// DenyList forces findings for the given strings even if no recognizer
	// fired. Matching is case-insensitive and by substring. Matches are
	// emitted with EntityType="DENY_LIST" and score 1.0; occurrences that
	// overlap or touch are emitted as one finding over their union. A term
	// that is also on AllowList is not matched. Use sparingly; for code-names
	// / brand strings that must always be redacted regardless of recognizer
	// coverage.
	DenyList []string

	// ContextEnhancement overrides defaults for the context-keyword score
	// boost. Zero values fall back to DefaultContextEnhancement().
	ContextEnhancement ContextEnhancement

	// DisableContextEnhancement turns off the context boost entirely.
	DisableContextEnhancement bool

	// DisableTextNormalization turns off zero-width / full-width text
	// normalization (see normalize.go). Normalization is on by default:
	// without it, an identifier typed with full-width characters or split by
	// invisible characters ("jane\u200B@example.com", card digits joined by
	// U+200D) matches no recognizer and is returned unredacted. Findings
	// always carry offsets into the caller's text either way.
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
//     (unless DisableTextNormalization). Steps 3 to 8 run on the result.
//  1. Filter recognizers by language and (optional) requested entity set.
//  2. Skip NER recognizers when DisableNER is set.
//  3. Dispatch surviving recognizers concurrently. When normalization changed
//     the text, pattern recognizers also run on the un-normalized text, for
//     the shadow pass after step 8.
//  4. Merge results.
//  5. Apply context-keyword score boost (so a weak pattern hit can clear a
//     score threshold when "phone:" / "ssn:" / etc. appears nearby).
//  6. Apply AllowList (drop false positives) and DenyList (forced findings).
//  7. Filter below ScoreThreshold.
//  8. Resolve span conflicts (keep highest score, then longest).
//  9. Map offsets back through normalization and ANSI stripping to the
//     caller's text. In between, when normalization changed the text, a
//     shadow pass runs steps 5 to 8 on the un-normalized findings and adds
//     back anything it covers that the result does not.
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

	// Then normalize zero-width and full-width characters (normalize.go), so
	// "jane\u200B@example.com" or a card in full-width digits reaches the
	// recognizers as ASCII. Offsets map back in two steps at the end:
	// normalized -> cleanText -> original. On text without such characters
	// norm.changed is false and both the text and the offsets are unchanged.
	// Allow- and deny-list entries are compared with the normalized text, so
	// they are normalized too, in both edge forms (see normalizeTerms); the
	// shadow pass after step 8 uses them as given.
	norm := identityNormalization(cleanText)
	denyList, allowList := cfg.DenyList, cfg.AllowList
	if !cfg.DisableTextNormalization {
		norm = normalizeText(cleanText)
		denyList, allowList = normalizeTerms(denyList), normalizeTerms(allowList)
	}
	text = norm.text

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
		// srcResults are the findings of a pattern recognizer on the
		// un-normalized text (cleanText offsets), set only when normalization
		// changed the text. See the shadow pass after step 8.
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
		if !norm.changed || ner {
			res, err := r.Analyze(ctx, text, cfg.Entities, cfg.Language)
			ch <- partial{results: res, err: err, modelBacked: ner}
			return
		}
		// Normalization changed the text and r is a pattern recognizer.
		// Normalization can also break a match: removing a zero-width space
		// between a label and an ID glues them ("IBAN\u200BDE…" -> "IBANDE…")
		// and the pattern's \b anchor no longer fits. Pattern recognizers
		// therefore also run on the un-normalized text; the shadow pass after
		// step 8 uses these findings so that nothing the un-normalized run
		// would redact is lost. Model-backed recognizers run on the
		// normalized text only (cost).
		//
		// A panic on the normalized text becomes an error here, so the
		// un-normalized pass still runs and can stand in for it.
		res, err := analyzeRecovering(ctx, r, text, cfg)
		srcRes, srcOK := analyzeSourcePass(ctx, r, cleanText, cfg)
		if err != nil && srcOK {
			// Only the normalized pass failed: the recognizer still
			// contributes what it finds without normalization, as it did
			// before normalization existed.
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
		srcAll  []RecognizerResult // shadow findings on cleanText, see after step 8
		nerAll  []RecognizerResult // copies of model-backed findings, for the shadow pass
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
		all = append(all, p.results...)
		srcAll = append(srcAll, p.srcResults...)
		if p.modelBacked && norm.changed {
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

	// Steps 5 to 8 on the normalized text. Wire the metrics callback so
	// anonde_conflicts_resolved_total{winner_kind, loser_kind} tracks
	// pattern-vs-NER arbitration in production. Cardinality is 2×2 since
	// the kinds collapse to {"ner","pattern"} regardless of recognizer name.
	rec := e.recorder()
	conflictCB := func(winner, loser RecognizerResult) {
		rec.ConflictResolved(conflictKind(winner), conflictKind(loser))
	}
	all = refineFindings(text, all, candidates, cfg, denyList, allowList, conflictCB)

	// 9a. Normalized text -> cleanText. No-op when normalization changed
	// nothing.
	all = norm.findingsToSource(all)

	// Shadow pass. When normalization changed the text, the pattern
	// recognizers' findings on cleanText go through steps 5 to 8 exactly as
	// they did before normalization existed (raw allow and deny entries, no
	// metrics). Whatever that run covers and the result above does not is
	// added back, so normalization can only add coverage: a wide normalized
	// finding winning a conflict cannot leave characters that the
	// un-normalized run redacted in the clear.
	//
	// Model-backed recognizers run only on the normalized text, but their
	// findings join the shadow pass too (mapped to cleanText): otherwise a
	// pattern that only matches after normalization could evict an NER span
	// above, and nothing in the shadow pass would restore what it covered.
	if norm.changed {
		srcAll = append(srcAll, norm.findingsToSource(nerAll)...)
		shadow := refineFindings(cleanText, srcAll, candidates, cfg, cfg.DenyList, cfg.AllowList, nil)
		all = backfillFindings(cleanText, all, shadow, cfg.RemoveConflicts)
	}

	// Emit per-finding metrics over the surviving set. Done here (vs.
	// upstream of conflict resolution) because we want the
	// score histogram + entities counter to reflect what the
	// anonymizer actually tokenizes; losers in a conflict don't
	// show up downstream and shouldn't be double-counted as
	// "detected".
	for _, r := range all {
		rec.EntityDetected(r.EntityType, r.RecognizerName, r.Score)
	}

	// 9b. cleanText -> original input. No-op when stripANSI found no escape
	// sequences (offsetMap == nil). Must be the last step so every
	// downstream consumer (anonymizer, vault, audit log) sees positions that
	// match the caller-supplied text exactly.
	_ = originalText // retained for clarity; the caller owns the slice.
	all = translateFindings(all, offsetMap)

	return all, nil
}

// refineFindings applies pipeline steps 5 to 8 to findings on text: context
// boost, deny and allow lists, score threshold, conflict resolution.
func refineFindings(text string, all []RecognizerResult, candidates []EntityRecognizer, cfg AnalysisConfig, denyList, allowList []string, conflictCB func(winner, loser RecognizerResult)) []RecognizerResult {
	// 5. Context-keyword score enhancement.
	if !cfg.DisableContextEnhancement && len(all) > 0 {
		ctxCfg := cfg.ContextEnhancement
		if ctxCfg.WindowChars == 0 && ctxCfg.Boost == 0 {
			ctxCfg = DefaultContextEnhancement()
		}
		keywords := CollectContextKeywords(candidates)
		all = EnhanceWithContext(text, all, keywords, ctxCfg)
	}

	// 6. AllowList (drop false positives), then DenyList (forced
	// redaction). The deny scan skips a term that is also allowed, which is
	// what the allow list did to such a term's hits when it ran second; a
	// merged deny span is never dropped by the allow list.
	if len(allowList) > 0 {
		all = applyAllowList(text, all, allowList)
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

	// 8. Conflict resolution. The text-aware resolver drops a loser's
	// leftover stretch that holds no letter or digit: a lone "\n" between
	// two findings would otherwise come back as a finding of its own and be
	// tokenized, taking the line break out of the anonymized text.
	if cfg.RemoveConflicts {
		all = RemoveConflictsInTextWithCallback(text, all, conflictCB)
	} else {
		SortResults(all)
	}
	return all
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

// analyzeSourcePass runs a pattern recognizer on the un-normalized text.
// ok is false if it failed; the failure is logged, and a panic here must
// not discard the recognizer's findings on the normalized text.
func analyzeSourcePass(ctx context.Context, r EntityRecognizer, src string, cfg AnalysisConfig) ([]RecognizerResult, bool) {
	res, err := analyzeRecovering(ctx, r, src, cfg)
	if err != nil {
		log.Printf("analyzer: pattern recognizer %s error on un-normalized text (tolerated): %v", r.Name(), err)
		return nil, false
	}
	return res, true
}

// scanDenyList returns DENY_LIST findings (score 1.0, recognizer
// DenyListScanner) that cover every case-insensitive occurrence of any
// denylisted string in text, overlapping occurrences included, at byte
// offsets into text. Terms are trimmed and lower-cased, duplicates dropped,
// and each is searched for as a substring of the lower-cased text, as in
// internal/content's DenyListMatcher. A term that is also on the allow list
// (same comparison as applyAllowList) is not searched, so a term in both
// lists is not redacted.
//
// Occurrences that overlap or touch are merged into one finding as they are
// found: "aa" in "aaaa" is one finding over all four bytes, not three. The
// covered bytes are the same, and memory grows with the number of separate
// spans, not with the number of hits; a periodic run with a long term would
// otherwise produce a finding per byte. There is deliberately no hit cap: a
// cap would leave the occurrences past it in clear text.
//
// Lower-casing can change a rune's UTF-8 length ("ẞ" -> "ß", "İ" -> "i"),
// so a hit's offsets in the lower-cased copy are mapped back to text through
// lowerWithOffsets; used as they are, they drift after such a rune and the
// finding covers the wrong bytes.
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
		for from := 0; from < len(lower); {
			i := strings.Index(lower[from:], needle)
			if i < 0 {
				break
			}
			pos := from + i
			if runEnd >= pos {
				runEnd = pos + len(needle) // overlaps or touches the run
			} else {
				if runEnd >= 0 {
					emit(runStart, runEnd)
				}
				runStart, runEnd = pos, pos+len(needle)
			}
			// Advance one byte, not len(needle): "aa" occurs in "aaa" at 0
			// and at 1, and skipping the second would leave the last "a" in
			// clear text. lower and needle are valid UTF-8, so a match can
			// only start on a rune boundary.
			from = pos + 1
		}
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

// lowerEdit records that bytes [dst, dst+dstLen) of a lower-cased copy came
// from bytes [src, src+srcLen) of its source, where the two lengths differ.
type lowerEdit struct{ dst, dstLen, src, srcLen int }

// lowerMap maps byte offsets in strings.ToLower(s) back to s. It lists only
// the runes whose lower case has a different UTF-8 length, in order; a nil
// map is the identity.
type lowerMap []lowerEdit

// lowerChangesLength reports whether strings.ToLower(s) moves any byte
// offset: some rune lower-cases to a different UTF-8 length, or an invalid
// byte, which strings.ToLower turns into the three-byte U+FFFD, is present.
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

// lowerWithOffsets returns strings.ToLower(s) and the map from its byte
// offsets back to s. Like strings.ToLower, it maps every rune through
// unicode.ToLower and writes U+FFFD for an invalid byte.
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

// span maps the non-empty span [start, end) of the lower-cased copy to the
// source bytes it came from. A span edge inside a changed rune widens to
// that whole rune.
func (m lowerMap) span(start, end int) (int, int) {
	return m.offset(start, false), m.offset(end-1, true)
}

// offset maps byte x of the lower-cased copy to the source: to the start of
// the source rune it belongs to, or with past set, to the end of that rune.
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

// applyAllowList drops findings whose matched substring (trimmed,
// case-insensitive) equals any allowlisted value.
func applyAllowList(text string, results []RecognizerResult, allow []string) []RecognizerResult {
	if len(results) == 0 {
		return results
	}
	allowed := make(map[string]struct{}, len(allow))
	for _, a := range allow {
		allowed[strings.ToLower(strings.TrimSpace(a))] = struct{}{}
	}
	out := results[:0]
	for _, r := range results {
		if r.Start < 0 || r.End > len(text) || r.Start > r.End {
			continue
		}
		match := strings.ToLower(strings.TrimSpace(text[r.Start:r.End]))
		if _, skip := allowed[match]; skip {
			continue
		}
		out = append(out, r)
	}
	return out
}
