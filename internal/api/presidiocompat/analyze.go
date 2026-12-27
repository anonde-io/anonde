package presidiocompat

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

// analyzeRequest is Presidio's AnalyzeRequest. Unknown keys are ignored, as
// Presidio's server does (its own API example sends "trace").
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

// resultJSON is one analyzer result, keys alphabetical as Presidio serialises
// them. recognition_metadata is an anonde addition that Presidio's server
// strips from REST responses.
type resultJSON struct {
	AnalysisExplanation *explanationJSON  `json:"analysis_explanation"`
	End                 int               `json:"end"`
	EntityType          string            `json:"entity_type"`
	RecognitionMetadata map[string]string `json:"recognition_metadata"`
	Score               float64           `json:"score"`
	Start               int               `json:"start"`
}

// explanationJSON is Presidio's AnalysisExplanation; pattern details are
// filled for ad-hoc recognizers only.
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
				// Client gone or server stopping: not worth logging, and never an empty
				// "clean" 200.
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
		// Validate even when unused, so a bad value is never accepted silently.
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

// adHocRecognizerName is the internal RecognizerName of ad-hoc findings. A
// caller-chosen name such as "GLiNERRecognizer" must never reach
// analyzer.RemoveConflicts, where it would claim the NER preference.
func adHocRecognizerName(i int) string {
	return fmt.Sprintf("%s%d", adHocRecognizerPrefix, i)
}

const adHocRecognizerPrefix = "presidiocompat.adhoc."

// analyzeText runs the engine and the ad-hoc recognizers on one text and
// returns Presidio-shaped results in code-point offsets.
//
// The engine applies the allow list, the score threshold and conflict
// resolution in that order, so dropping a finding never takes text it had
// displaced. The entity filter and a regex allow list can only run after the
// engine; when either drops an engine finding, that finding may have won a
// conflict, so the engine is asked again for its unresolved findings and
// every one passing the filters is kept. Ad-hoc findings pass their own
// threshold and allow list, then everything merges (mergeFindings).
//
// Metrics: engine calls record no findings (engineView); each returned
// finding is recorded once (recordFindings), and conflicts once: the first
// call's count only if its resolution stands, else mergeFindings resolves
// them again.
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

// engineFindings runs the engine and appends the findings that pass the
// entity filter and regex allow list, skipping duplicates of have. dropped
// reports whether a filter removed one.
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

// adHocMetricsRecognizer is the recorder label for ad-hoc findings (with
// metrics.CustomEntityType): request-chosen names would grow /metrics without
// bound and leak caller text into telemetry.
const adHocMetricsRecognizer = "PresidioAdHocRecognizer"

// engineView returns the engine for one analyzeText call: for an
// *analyzer.AnalyzerEngine, a fresh engine over the same registry that
// records on rec, since the engine would otherwise record every finding of
// each of a request's calls. Any other Analyzer is used as is.
func (s *server) engineView(rec metrics.Recorder) Analyzer {
	e, ok := s.deps.Analyzer.(*analyzer.AnalyzerEngine)
	if !ok || e == nil {
		return s.deps.Analyzer
	}
	v := analyzer.NewAnalyzerEngine(e.Registry)
	v.SetMetrics(rec)
	return v
}

// recordFindings records each returned finding once, as the native API does;
// ad-hoc ones as metrics.CustomEntityType.
func (s *server) recordFindings(fs []finding) {
	for _, f := range fs {
		if f.adHoc != nil || strings.HasPrefix(f.res.RecognizerName, adHocRecognizerPrefix) {
			s.deps.Metrics.EntityDetected(metrics.CustomEntityType, adHocMetricsRecognizer, f.res.Score)
			continue
		}
		s.deps.Metrics.EntityDetected(f.res.EntityType, f.res.RecognizerName, f.res.Score)
	}
}

// conflictLog is the first engine call's Recorder: it keeps conflict
// observations until analyzeText knows whether that resolution stands, and
// drops the rest.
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

func (c *conflictLog) replay(rec metrics.Recorder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.pairs {
		rec.ConflictResolved(p[0], p[1])
	}
}

// mergeFindings resolves overlaps with the engine's conflict resolution
// (analyzer.RemoveConflictsWithCallback), but a loser is not dropped whole:
// each stretch of it that no survivor covers comes back as a finding of that
// loser, going to the one the engine would pick when several cover it (a UUID
// or coordinate pair last). Only-white-space stretches are dropped and edge
// white space holding a line break is trimmed. Each output is matched back
// to its input, so display name, explanation and ad-hoc pattern are that
// input's.
//
// Invariant: output coverage is a superset of input coverage, except white
// space in leftover stretches. O(n log n); checks the request's budget.
func mergeFindings(text string, in []finding, b *matchBudget, cb func(winner, loser analyzer.RecognizerResult)) ([]finding, error) {
	if len(in) == 0 {
		return nil, nil
	}
	results := make([]analyzer.RecognizerResult, len(in))
	for i, f := range in {
		results[i] = f.res
	}
	resolved := analyzer.RemoveConflictsWithCallback(results, cb)
	if err := b.spend(len(in)); err != nil {
		return nil, err
	}

	// Outputs equal to an input are that input; the rest are leftover stretches.
	byKey := make(map[analyzer.RecognizerResult][]int, len(in))
	for i, f := range in {
		byKey[f.res] = append(byKey[f.res], i)
	}
	out := make([]finding, 0, len(resolved))
	var pieces []analyzer.RecognizerResult
	for _, r := range resolved {
		if idx := byKey[r]; len(idx) > 0 {
			byKey[r] = idx[1:]
			out = append(out, in[idx[0]])
			continue
		}
		if onlySpace(text, r.Start, r.End) {
			continue
		}
		r.Start, r.End = trimLineBreakEdges(text, r.Start, r.End)
		pieces = append(pieces, r)
	}
	out = append(out, leftoverSources(in, pieces)...)
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].res.Start != out[b].res.Start {
			return out[a].res.Start < out[b].res.Start
		}
		return out[a].res.End < out[b].res.End
	})
	return out, nil
}

// leftoverSources returns a finding per leftover stretch, copied from the
// input it came from: among same type, score and recognizer inputs
// containing it, the longest then leftmost (the engine's order). Pieces of
// one kind never overlap, so one sweep per kind with a heap of open inputs
// finds them all: O(n log n).
func leftoverSources(in []finding, pieces []analyzer.RecognizerResult) []finding {
	if len(pieces) == 0 {
		return nil
	}
	type kind struct {
		entity, recognizer string
		score              float64
	}
	kindOf := func(r analyzer.RecognizerResult) kind { return kind{r.EntityType, r.RecognizerName, r.Score} }
	inputs := make(map[kind][]int)
	for i, f := range in {
		inputs[kindOf(f.res)] = append(inputs[kindOf(f.res)], i)
	}
	byKind := make(map[kind][]analyzer.RecognizerResult)
	var order []kind
	for _, p := range pieces {
		k := kindOf(p)
		if _, ok := byKind[k]; !ok {
			order = append(order, k)
		}
		byKind[k] = append(byKind[k], p)
	}

	out := make([]finding, 0, len(pieces))
	for _, k := range order {
		ps, idx := byKind[k], inputs[k]
		sort.Slice(ps, func(a, b int) bool { return ps[a].Start < ps[b].Start })
		sort.Slice(idx, func(a, b int) bool { return in[idx[a]].res.Start < in[idx[b]].res.Start })
		open := &sourceHeap{in: in}
		next := 0
		for _, p := range ps {
			for next < len(idx) && in[idx[next]].res.Start <= p.Start {
				heap.Push(open, idx[next])
				next++
			}
			// An input ending before this piece cannot contain a later one: pieces of a
			// kind do not overlap.
			for open.Len() > 0 && in[open.idx[0]].res.End < p.End {
				heap.Pop(open)
			}
			var g finding
			if open.Len() > 0 {
				g = in[open.idx[0]]
			} else {
				// Not reachable: every stretch lies inside its loser; keep coverage anyway.
				g = finding{display: p.RecognizerName, originalScore: p.Score}
			}
			g.res = p
			g.backfill = true
			out = append(out, g)
		}
	}
	return out
}

// sourceHeap holds indexes into in, longest span first, then leftmost.
type sourceHeap struct {
	in  []finding
	idx []int
}

func (h *sourceHeap) Len() int { return len(h.idx) }
func (h *sourceHeap) Less(i, j int) bool {
	a, b := h.in[h.idx[i]].res, h.in[h.idx[j]].res
	if la, lb := a.End-a.Start, b.End-b.Start; la != lb {
		return la > lb
	}
	if a.Start != b.Start {
		return a.Start < b.Start
	}
	return a.End < b.End
}
func (h *sourceHeap) Swap(i, j int) { h.idx[i], h.idx[j] = h.idx[j], h.idx[i] }
func (h *sourceHeap) Push(x any)    { h.idx = append(h.idx, x.(int)) }
func (h *sourceHeap) Pop() any {
	x := h.idx[len(h.idx)-1]
	h.idx = h.idx[:len(h.idx)-1]
	return x
}

// trimLineBreakEdges narrows [start, end) past an edge run of white space
// that holds a line break, as the engine's resolver does: the line break is
// layout and would be lost when the piece is replaced. Other edge white
// space stays. The span must not be white space only.
func trimLineBreakEdges(text string, start, end int) (int, int) {
	if start < 0 || end > len(text) || start >= end {
		return start, end
	}
	i, brk := start, false
	for i < end {
		r, n := utf8.DecodeRuneInString(text[i:end])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		i += n
	}
	if brk {
		start = i
	}
	j, brk := end, false
	for j > start {
		r, n := utf8.DecodeLastRuneInString(text[start:j])
		if !unicode.IsSpace(r) {
			break
		}
		brk = brk || isLineBreak(r)
		j -= n
	}
	if brk {
		end = j
	}
	return start, end
}

// isLineBreak reports whether r ends a line (LF, CR, VT, FF, NEL, Unicode
// separators).
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// onlySpace reports whether text[start:end] is all white space; a span
// outside text is not.
func onlySpace(text string, start, end int) bool {
	if start < 0 || end > len(text) || start > end {
		return false
	}
	return strings.TrimFunc(text[start:end], unicode.IsSpace) == ""
}

// conflictKind labels a finding for anonde_conflicts_resolved_total: "ner"
// for model-backed recognizers, else "pattern".
func conflictKind(recognizer string) string {
	if isModelBackedName(recognizer) {
		return "ner"
	}
	return "pattern"
}

// applyRequestContext boosts anonde's findings with the request's context
// words, by Presidio's rule: a recognizer context keyword that is a
// substring of a context word. The engine's boost (+0.35, cap 1.0) applies
// at most once; a finding it already boosted from its text window is left
// alone. The engine applied the threshold first, so context cannot revive a
// below-threshold finding.
func (s *server) applyRequestContext(text string, findings []finding, p *analyzePlan) {
	if len(p.context) == 0 || len(findings) == 0 {
		return
	}
	keywords := analyzer.CollectContextKeywords(s.engineCandidates(p))
	enh := analyzer.DefaultContextEnhancement()
	// The engine's window check: a finding it would boost was boosted already.
	probe := make([]analyzer.RecognizerResult, len(findings))
	for i, f := range findings {
		probe[i] = f.res
	}
	analyzer.EnhanceWithContext(text, probe, keywords, enh)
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

// engineCandidates mirrors the engine's recognizer selection (language, NER
// switch, entity filter), so context keywords come from the recognizers it
// ran.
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
