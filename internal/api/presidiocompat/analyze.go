package presidiocompat

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

// analyzeRequest is Presidio's AnalyzeRequest. Unknown keys are ignored,
// as Presidio's server ignores them (its own API example sends "trace",
// which no Presidio version reads).
type analyzeRequest struct {
	Text                  json.RawMessage   `json:"text"`
	Language              *string           `json:"language"`
	Entities              []string          `json:"entities"`
	CorrelationID         *string           `json:"correlation_id"`
	ScoreThreshold        *float64          `json:"score_threshold"`
	ReturnDecisionProcess *bool             `json:"return_decision_process"`
	AdHocRecognizers      []json.RawMessage `json:"ad_hoc_recognizers"`
	Context               []string          `json:"context"`
	AllowList             []string          `json:"allow_list"`
	AllowListMatch        *string           `json:"allow_list_match"`
	RegexFlags            *int              `json:"regex_flags"`
}

// resultJSON is one analyzer result. Keys are in alphabetical order, as
// Presidio's server serialises them (json.dumps with sort_keys).
// recognition_metadata is an anonde addition: Presidio's server strips it
// from REST responses.
type resultJSON struct {
	AnalysisExplanation *explanationJSON  `json:"analysis_explanation"`
	End                 int               `json:"end"`
	EntityType          string            `json:"entity_type"`
	RecognitionMetadata map[string]string `json:"recognition_metadata"`
	Score               float64           `json:"score"`
	Start               int               `json:"start"`
}

// explanationJSON is Presidio's AnalysisExplanation. For anonde's own
// recognizers only the recognizer, the scores and a request-context word
// are filled; pattern details are reported for ad-hoc recognizers only.
type explanationJSON struct {
	Recognizer              string  `json:"recognizer"`
	PatternName             *string `json:"pattern_name"`
	Pattern                 *string `json:"pattern"`
	OriginalScore           float64 `json:"original_score"`
	Score                   float64 `json:"score"`
	TextualExplanation      *string `json:"textual_explanation"`
	ScoreContextImprovement float64 `json:"score_context_improvement"`
	SupportiveContextWord   string  `json:"supportive_context_word"`
	ValidationResult        *bool   `json:"validation_result"`
	RegexFlags              *int    `json:"regex_flags"`
}

// analyzePlan is a validated, compiled analyze request, shared by every
// text of a batch.
type analyzePlan struct {
	language       string
	want           map[string]bool     // upper-cased entity names + aliases; nil = all
	reportAs       map[string][]string // result type -> requested names; nil = as is
	engineEntities []string
	threshold      float64
	adHoc          []*adHocRecognizer
	allow          *allowList
	context        []string // lower-cased request context words
	explain        bool
	correlationID  string
}

// finding is one result on its way to the response, in byte offsets.
type finding struct {
	res           analyzer.RecognizerResult
	display       string // recognizer name reported to the caller
	originalScore float64
	contextWord   string
	adHoc         *adHocPattern
	flags         int
	backfill      bool // the uncovered part of a finding that lost a conflict
}

func (s *server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	span := s.deps.Metrics.Request("presidio_analyze")
	status := "error"
	defer func() { span.Done(status) }()

	if s.deps.Analyzer == nil {
		writeError(w, http.StatusServiceUnavailable, "analyzer is not configured on this server")
		return
	}
	if !s.deps.Ready() {
		writeError(w, http.StatusServiceUnavailable, "anonde is starting")
		return
	}
	var req analyzeRequest
	if aerr := decodeBody(r, &req, http.StatusBadRequest); aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	texts, batch, aerr := parseTexts(req.Text)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	plan, aerr := s.buildPlan(&req)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	bytesIn := 0
	for _, t := range texts {
		bytesIn += len(t)
	}
	span.BytesIn(bytesIn)

	budget := &matchBudget{ctx: r.Context(), deadline: time.Now().Add(s.regexBudget)}
	found := 0
	out := make([][]resultJSON, len(texts))
	for i, text := range texts {
		res, err := s.analyzeText(r.Context(), text, plan, span, budget, &found)
		if err != nil {
			if aerr := budgetError(err); aerr != nil {
				writeError(w, aerr.status, aerr.msg)
				return
			}
			if r.Context().Err() != nil {
				// The client has gone (or the server is stopping): not a
				// failure worth logging, and never an empty "clean" 200.
				writeError(w, http.StatusServiceUnavailable, "the request was cancelled before the analysis finished")
				return
			}
			s.logFailure(r, "/analyze", err, "correlation_id", plan.correlationID)
			writeError(w, http.StatusInternalServerError, "Analysis failed; see the server log for the request id")
			return
		}
		out[i] = res
	}
	var n int
	if batch {
		n = writeJSON(w, http.StatusOK, out)
	} else {
		n = writeJSON(w, http.StatusOK, out[0])
	}
	span.BytesOut(n)
	status = "ok"
}

// parseTexts accepts text as one string or an array of strings (a batch).
func parseTexts(raw json.RawMessage) ([]string, bool, *apiError) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false, newAPIError(http.StatusBadRequest, "No text provided")
	}
	if raw[0] == '[' {
		var texts []string
		if err := json.Unmarshal(raw, &texts); err != nil {
			return nil, false, newAPIError(http.StatusBadRequest, "Invalid input, text must be a string or an array of strings")
		}
		if len(texts) == 0 {
			return nil, false, newAPIError(http.StatusBadRequest, "No text provided")
		}
		return texts, true, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return nil, false, newAPIError(http.StatusBadRequest, "Invalid input, text must be a string or an array of strings")
	}
	if text == "" {
		return nil, false, newAPIError(http.StatusBadRequest, "No text provided")
	}
	return []string{text}, false, nil
}

// buildPlan validates every request field once per request.
func (s *server) buildPlan(req *analyzeRequest) (*analyzePlan, *apiError) {
	if req.Language == nil || strings.TrimSpace(*req.Language) == "" {
		return nil, newAPIError(http.StatusBadRequest, "No language provided")
	}
	p := &analyzePlan{
		language:  normalizeLanguage(*req.Language),
		threshold: s.deps.DefaultScoreThreshold,
	}
	if req.ScoreThreshold != nil {
		p.threshold = *req.ScoreThreshold
	}
	p.want, p.reportAs = expandEntities(req.Entities)
	for e := range p.want {
		p.engineEntities = append(p.engineEntities, e)
	}
	sort.Strings(p.engineEntities)
	ctxWords, aerr := parseContextWords(req.Context, "context")
	if aerr != nil {
		return nil, aerr
	}
	p.context = ctxWords
	if req.RegexFlags != nil {
		// Validate even when no regex allow list uses them, so a bad
		// value is never accepted silently.
		if err := validateRegexFlags(*req.RegexFlags); err != nil {
			return nil, newAPIError(http.StatusBadRequest, "regex_flags: "+err.Error())
		}
	}
	src := &sourceBudget{}
	adHoc, aerr := parseAdHoc(req.AdHocRecognizers, src)
	if aerr != nil {
		return nil, aerr
	}
	for _, rec := range adHoc {
		// Presidio runs an ad-hoc recognizer only for its own language and,
		// when the request names entities, only if its entity is named.
		if rec.language != p.language {
			continue
		}
		if p.want != nil && !p.want[strings.ToUpper(rec.entity)] {
			continue
		}
		rec.reqHit = firstInAny(rec.context, p.context)
		p.adHoc = append(p.adHoc, rec)
	}
	p.allow, aerr = parseAllowList(req.AllowList, req.AllowListMatch, req.RegexFlags, src)
	if aerr != nil {
		return nil, aerr
	}
	p.explain = req.ReturnDecisionProcess != nil && *req.ReturnDecisionProcess
	if req.CorrelationID != nil {
		p.correlationID = *req.CorrelationID
	}
	return p, nil
}

// adHocRecognizerName is the internal RecognizerName of an ad-hoc
// recognizer's findings during conflict resolution. A caller-chosen name
// never reaches analyzer.RemoveConflicts: a name such as
// "GLiNERRecognizer" would otherwise claim the NER preference.
func adHocRecognizerName(i int) string {
	return fmt.Sprintf("%s%d", adHocRecognizerPrefix, i)
}

// adHocRecognizerPrefix starts every adHocRecognizerName.
const adHocRecognizerPrefix = "presidiocompat.adhoc."

// analyzeText runs the live engine and the request's ad-hoc recognizers
// on one text and returns Presidio-shaped results in code-point offsets.
//
// The engine applies the exact allow list, the score threshold and its
// own conflict resolution, in that order, so dropping a finding never
// takes text it had displaced with it. Two filters can only run after the
// engine: the request's entities (a recognizer may return types it was
// not asked for) and a regex allow list. When either drops one of the
// engine's findings, that finding may have won a conflict and taken an
// overlapping one with it, so the engine is asked again for its
// unresolved findings, and every one that passes the filters is kept.
// Ad-hoc findings pass their own threshold and allow list, then
// everything merges without losing coverage (mergeFindings).
//
// Metrics: the engine calls record no findings themselves (engineView).
// Each returned finding is recorded once at the end (recordFindings), and
// each conflict once: the first engine call's conflicts count only when
// its resolution stands, otherwise mergeFindings resolves them again.
func (s *server) analyzeText(ctx context.Context, text string, p *analyzePlan, span metrics.RequestSpan, budget *matchBudget, found *int) ([]resultJSON, error) {
	cfg := analyzer.AnalysisConfig{
		Language:                 p.language,
		Entities:                 p.engineEntities,
		ScoreThreshold:           p.threshold,
		RemoveConflicts:          true,
		DisableNER:               s.deps.DisableNER,
		AllowList:                p.allow.engineTerms(),
		DisableTextNormalization: s.deps.DisableTextNormalization,
	}
	conflicts := &conflictLog{}
	findings, dropped, err := s.engineFindings(ctx, s.engineView(conflicts), text, cfg, p, span, budget, nil)
	if err != nil {
		return nil, err
	}
	if dropped {
		cfg.RemoveConflicts = false
		if findings, _, err = s.engineFindings(ctx, s.engineView(metrics.NewNoop()), text, cfg, p, span, budget, findings); err != nil {
			return nil, err
		}
	} else {
		conflicts.replay(s.deps.Metrics)
	}
	s.applyRequestContext(text, findings, p)

	toks := &textTokens{text: text}
	for i, rec := range p.adHoc {
		matches, err := rec.analyze(text, toks, budget, found)
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			if m.score < p.threshold {
				continue
			}
			allowed, err := p.allow.allows(text[m.start:m.end], budget)
			if err != nil {
				return nil, err
			}
			if allowed {
				continue
			}
			pat := m.pattern
			findings = append(findings, finding{
				res: analyzer.RecognizerResult{
					Start: m.start, End: m.end, Score: m.score,
					EntityType: rec.entity, RecognizerName: adHocRecognizerName(i),
				},
				display:       rec.name,
				originalScore: m.originalScore,
				contextWord:   m.contextWord,
				adHoc:         &pat,
				flags:         rec.flags,
			})
		}
	}

	merged, err := mergeFindings(text, findings, budget, func(winner, loser analyzer.RecognizerResult) {
		s.deps.Metrics.ConflictResolved(conflictKind(winner.RecognizerName), conflictKind(loser.RecognizerName))
	})
	if err != nil {
		return nil, err
	}
	s.recordFindings(merged)

	spans := make([][2]int, len(merged))
	for i, f := range merged {
		spans[i] = [2]int{f.res.Start, f.res.End}
	}
	runeSpans := byteSpansToRunes(text, spans)
	out := make([]resultJSON, 0, len(merged))
	for i, f := range merged {
		names := p.reportAs[strings.ToUpper(f.res.EntityType)]
		if len(names) == 0 {
			names = []string{f.res.EntityType}
		}
		for _, name := range names {
			rj := resultJSON{
				Start:               runeSpans[i][0],
				End:                 runeSpans[i][1],
				EntityType:          name,
				Score:               f.res.Score,
				RecognitionMetadata: map[string]string{"recognizer_name": f.display},
			}
			if p.explain {
				rj.AnalysisExplanation = f.explanation()
			}
			out = append(out, rj)
		}
	}
	return out, nil
}

// engineFindings runs the engine a and appends to have its findings that
// pass the request's entity filter and regex allow list, skipping exact
// duplicates of what have already holds. dropped reports whether a
// filter removed one.
func (s *server) engineFindings(ctx context.Context, a Analyzer, text string, cfg analyzer.AnalysisConfig, p *analyzePlan, span metrics.RequestSpan, budget *matchBudget, have []finding) (out []finding, dropped bool, err error) {
	start := time.Now()
	results, err := a.Analyze(ctx, text, cfg)
	span.AnalyzeDuration(s.deps.AnalyzerBackend, time.Since(start).Seconds())
	if err != nil {
		return nil, false, err
	}
	seen := make(map[analyzer.RecognizerResult]bool, len(have))
	for _, f := range have {
		seen[f.res] = true
	}
	out = have
	for _, res := range results {
		if res.Start < 0 || res.End > len(text) || res.Start > res.End {
			// Unmappable: fail closed rather than drop a finding.
			return nil, false, fmt.Errorf("engine returned an invalid span [%d,%d) for a %d-byte text", res.Start, res.End, len(text))
		}
		if res.Start == res.End || seen[res] {
			continue // covers no text, or already kept
		}
		if p.want != nil && !p.want[strings.ToUpper(res.EntityType)] {
			dropped = true
			continue
		}
		if p.allow.isRegex() {
			allowed, err := p.allow.allows(text[res.Start:res.End], budget)
			if err != nil {
				return nil, false, err
			}
			if allowed {
				dropped = true
				continue
			}
		}
		seen[res] = true
		out = append(out, finding{res: res, display: res.RecognizerName, originalScore: res.Score})
	}
	return out, dropped, nil
}

// adHocMetricsRecognizer is the recognizer label ad-hoc findings are
// recorded under, with entity type metrics.CustomEntityType: both names
// are request-chosen, and a label value per request would grow /metrics
// without bound and carry caller text into the telemetry heartbeat.
const adHocMetricsRecognizer = "PresidioAdHocRecognizer"

// engineView returns the engine for one analyzeText call: when the
// server's Analyzer is an *analyzer.AnalyzerEngine, a fresh engine over
// the same live registry that records on rec instead of the server's
// Recorder (the engine would otherwise record every finding of every
// call, and a request may need two calls). Any other Analyzer is used as
// is.
func (s *server) engineView(rec metrics.Recorder) Analyzer {
	e, ok := s.deps.Analyzer.(*analyzer.AnalyzerEngine)
	if !ok || e == nil {
		return s.deps.Analyzer
	}
	v := analyzer.NewAnalyzerEngine(e.Registry)
	v.SetMetrics(rec)
	return v
}

// recordFindings records each finding a response returns once, as the
// engine does on the native API: by its type and recognizer, or for an
// ad-hoc recognizer as metrics.CustomEntityType.
func (s *server) recordFindings(fs []finding) {
	for _, f := range fs {
		if f.adHoc != nil || strings.HasPrefix(f.res.RecognizerName, adHocRecognizerPrefix) {
			s.deps.Metrics.EntityDetected(metrics.CustomEntityType, adHocMetricsRecognizer, f.res.Score)
			continue
		}
		s.deps.Metrics.EntityDetected(f.res.EntityType, f.res.RecognizerName, f.res.Score)
	}
}

// conflictLog is the Recorder of the first engine call. It keeps the
// engine's conflict observations until analyzeText knows whether that
// call's resolution stands, and drops everything else.
type conflictLog struct {
	mu    sync.Mutex
	pairs [][2]string
}

func (c *conflictLog) Request(op string) metrics.RequestSpan {
	return metrics.NewNoop().Request(op)
}
func (c *conflictLog) EntityDetected(string, string, float64) {}
func (c *conflictLog) VaultOp(string)                         {}
func (c *conflictLog) PolicyDenied(string)                    {}
func (c *conflictLog) ConflictResolved(winnerKind, loserKind string) {
	c.mu.Lock()
	c.pairs = append(c.pairs, [2]string{winnerKind, loserKind})
	c.mu.Unlock()
}

// replay records the kept conflicts on rec.
func (c *conflictLog) replay(rec metrics.Recorder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.pairs {
		rec.ConflictResolved(p[0], p[1])
	}
}

// mergeFindings resolves overlapping findings with anonde's conflict
// rules, then gives back every stretch of text an input finding covered
// that no surviving finding covers. analyzer.RemoveConflicts drops a
// partly overlapping loser whole; on its own that would leave the part
// of the loser outside the winner in the clear. Each uncovered stretch
// goes to the strongest loser that covers it (highest score, then
// longest, then leftmost) and is returned as a finding of that loser
// (its type, score and recognizer), trimmed of surrounding white space.
//
// Invariant: the bytes covered by the output are a superset of the bytes
// covered by the input (white space at the edges of a give-back aside).
// It runs in O(n log n) and checks the request's budget as it goes.
func mergeFindings(text string, in []finding, b *matchBudget, cb func(winner, loser analyzer.RecognizerResult)) ([]finding, error) {
	if len(in) == 0 {
		return nil, nil
	}
	results := make([]analyzer.RecognizerResult, len(in))
	for i, f := range in {
		results[i] = f.res
	}
	kept := analyzer.RemoveConflictsWithCallback(results, cb)
	if err := b.spend(len(in)); err != nil {
		return nil, err
	}

	// Match survivors back to their findings, by identity; equal results
	// are interchangeable.
	byKey := make(map[analyzer.RecognizerResult][]int, len(in))
	for i, f := range in {
		byKey[f.res] = append(byKey[f.res], i)
	}
	used := make([]bool, len(in))
	out := make([]finding, 0, len(kept))
	covered := make([][2]int, 0, len(kept))
	for _, r := range kept {
		idx := byKey[r]
		if len(idx) == 0 {
			continue // not reachable: RemoveConflicts returns its inputs
		}
		used[idx[0]] = true
		byKey[r] = idx[1:]
		out = append(out, in[idx[0]])
		covered = append(covered, [2]int{r.Start, r.End})
	}
	covered = unionSpans(covered)

	// Losers, strongest first; rank is the index in this order.
	var losers []int
	for i := range in {
		if !used[i] {
			losers = append(losers, i)
		}
	}
	sort.SliceStable(losers, func(a, b int) bool {
		ra, rb := in[losers[a]].res, in[losers[b]].res
		if ra.Score != rb.Score {
			return ra.Score > rb.Score
		}
		if la, lb := ra.End-ra.Start, rb.End-rb.Start; la != lb {
			return la > lb
		}
		return ra.Start < rb.Start
	})
	pieces, err := backfill(text, in, losers, covered, b)
	if err != nil {
		return nil, err
	}
	out = append(out, pieces...)
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].res.Start != out[b].res.Start {
			return out[a].res.Start < out[b].res.Start
		}
		return out[a].res.End < out[b].res.End
	})
	return out, nil
}

// backfill sweeps the text once: between consecutive span boundaries,
// a stretch no survivor covers goes to the strongest loser over it, and
// consecutive stretches of one loser join into one piece.
func backfill(text string, in []finding, losers []int, covered [][2]int, b *matchBudget) ([]finding, error) {
	if len(losers) == 0 {
		return nil, nil
	}
	points := make([]int, 0, 2*len(losers)+2*len(covered))
	for _, li := range losers {
		points = append(points, in[li].res.Start, in[li].res.End)
	}
	for _, c := range covered {
		points = append(points, c[0], c[1])
	}
	sort.Ints(points)
	points = slices.Compact(points)
	byStart := make([]int, len(losers)) // ranks, by loser start
	for i := range byStart {
		byStart[i] = i
	}
	sort.Slice(byStart, func(a, c int) bool { return in[losers[byStart[a]]].res.Start < in[losers[byStart[c]]].res.Start })

	var out []finding
	active := &rankHeap{}
	next, ci := 0, 0
	run, runStart, runEnd := -1, 0, 0
	flush := func() {
		if run < 0 {
			return
		}
		piece := trimSpaceSpan(text, [2]int{runStart, runEnd})
		if piece[1] > piece[0] {
			g := in[losers[run]]
			g.res.Start, g.res.End = piece[0], piece[1]
			g.backfill = true
			out = append(out, g)
		}
		run = -1
	}
	for k := 0; k+1 < len(points); k++ {
		if k%4096 == 4095 {
			if err := b.spend(4096); err != nil {
				return nil, err
			}
		}
		lo, hi := points[k], points[k+1]
		for next < len(byStart) && in[losers[byStart[next]]].res.Start <= lo {
			heap.Push(active, byStart[next])
			next++
		}
		for active.Len() > 0 && in[losers[(*active)[0]]].res.End <= lo {
			heap.Pop(active)
		}
		for ci < len(covered) && covered[ci][1] <= lo {
			ci++
		}
		owner := -1
		if active.Len() > 0 && !(ci < len(covered) && covered[ci][0] <= lo) {
			owner = (*active)[0]
		}
		if owner == run && runEnd == lo {
			runEnd = hi
			continue
		}
		flush()
		if owner >= 0 {
			run, runStart, runEnd = owner, lo, hi
		}
	}
	flush()
	return out, nil
}

// rankHeap is a min-heap of loser ranks (strongest first).
type rankHeap []int

func (h rankHeap) Len() int           { return len(h) }
func (h rankHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h rankHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *rankHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *rankHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// unionSpans sorts spans and merges the ones that overlap or touch.
func unionSpans(spans [][2]int) [][2]int {
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	out := spans[:0]
	for _, s := range spans {
		if n := len(out); n > 0 && s[0] <= out[n-1][1] {
			if s[1] > out[n-1][1] {
				out[n-1][1] = s[1]
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// trimSpaceSpan narrows a span by the Unicode white space at its edges.
func trimSpaceSpan(text string, s [2]int) [2]int {
	for s[0] < s[1] {
		r, size := utf8.DecodeRuneInString(text[s[0]:s[1]])
		if !unicode.IsSpace(r) {
			break
		}
		s[0] += size
	}
	for s[0] < s[1] {
		r, size := utf8.DecodeLastRuneInString(text[s[0]:s[1]])
		if !unicode.IsSpace(r) {
			break
		}
		s[1] -= size
	}
	return s
}

// conflictKind labels a finding for anonde_conflicts_resolved_total, as
// the engine does: "ner" for model-backed recognizers, else "pattern".
func conflictKind(recognizer string) string {
	if isModelBackedName(recognizer) {
		return "ner"
	}
	return "pattern"
}

// applyRequestContext honours the request's context words for anonde's
// own findings, with Presidio's rule: a finding is boosted when one of
// its recognizer's context keywords is a substring of a request context
// word. The boost is the engine's own (+0.35, capped at 1.0), applied at
// most once: a finding the engine already boosted from its text window
// is left alone. The engine applied the score threshold before this, so
// request context raises the scores of findings above the threshold; it
// cannot bring back one below it (the engine has already resolved
// conflicts without it).
func (s *server) applyRequestContext(text string, findings []finding, p *analyzePlan) {
	if len(p.context) == 0 || len(findings) == 0 {
		return
	}
	keywords := analyzer.CollectContextKeywords(s.engineCandidates(p))
	enh := analyzer.DefaultContextEnhancement()
	// One pass of the engine's own window check over every finding: a
	// finding it would boost has its keyword in the text window, so the
	// engine boosted it already.
	probe := make([]analyzer.RecognizerResult, len(findings))
	for i, f := range findings {
		probe[i] = f.res
	}
	analyzer.EnhanceWithContext(text, probe, keywords, enh)
	// The supportive word depends only on the entity type.
	words := map[string]string{}
	for i := range findings {
		f := &findings[i]
		if probe[i].Score != f.res.Score {
			continue
		}
		word, ok := words[f.res.EntityType]
		if !ok {
			var lowered []string
			for _, k := range keywords[f.res.EntityType] {
				if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
					lowered = append(lowered, k)
				}
			}
			if j := firstInAny(lowered, p.context); j >= 0 {
				word = lowered[j]
			}
			words[f.res.EntityType] = word
		}
		if word == "" {
			continue
		}
		f.res.Score = math.Min(f.res.Score+enh.Boost, 1.0)
		f.contextWord = word
	}
}

// engineCandidates mirrors the engine's recognizer selection for a
// request (language, NER switch, entity filter), so context keywords are
// collected from the same recognizers the engine ran.
func (s *server) engineCandidates(p *analyzePlan) []analyzer.EntityRecognizer {
	recs := s.recognizersFor(p.language)
	if p.want == nil {
		return recs
	}
	out := recs[:0:0]
	for _, rec := range recs {
		for _, e := range rec.SupportedEntities() {
			if p.want[e] {
				out = append(out, rec)
				break
			}
		}
	}
	return out
}

// explanation is the minimal analysis_explanation for a finding.
func (f finding) explanation() *explanationJSON {
	e := &explanationJSON{
		Recognizer:              f.display,
		OriginalScore:           f.originalScore,
		Score:                   f.res.Score,
		ScoreContextImprovement: f.res.Score - f.originalScore,
		SupportiveContextWord:   f.contextWord,
	}
	var text string
	if f.adHoc != nil {
		name, pattern, flags := f.adHoc.name, f.adHoc.regex, f.flags
		text = fmt.Sprintf("Detected by `%s` using pattern `%s`", f.display, name)
		e.PatternName, e.Pattern, e.RegexFlags = &name, &pattern, &flags
	}
	if f.backfill {
		if text == "" {
			text = "Detected by `" + f.display + "`"
		}
		text += "; the part not covered by an overlapping result that took precedence"
	}
	if text != "" {
		e.TextualExplanation = &text
	}
	return e
}
