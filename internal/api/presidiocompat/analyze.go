package presidiocompat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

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
	want           map[string]bool // upper-cased entity names + aliases; nil = all
	engineEntities []string
	threshold      float64
	// engineThreshold is passed to the engine. It is 0 when the request
	// carries context words, because the context boost below must see
	// findings the threshold would otherwise drop.
	engineThreshold float64
	adHoc           []*adHocRecognizer
	allow           *allowList
	context         []string // lower-cased request context words
	explain         bool
	correlationID   string
}

// finding is one result on its way to the response, in byte offsets.
type finding struct {
	res           analyzer.RecognizerResult
	display       string // recognizer name reported to the caller
	originalScore float64
	contextWord   string
	adHoc         *adHocPattern
	flags         int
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

	out := make([][]resultJSON, len(texts))
	for i, text := range texts {
		res, err := s.analyzeText(r.Context(), text, plan, span)
		if err != nil {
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
	p.want = expandEntities(req.Entities)
	for e := range p.want {
		p.engineEntities = append(p.engineEntities, e)
	}
	if len(req.Context) > maxContextWords {
		return nil, newAPIError(http.StatusBadRequest, fmt.Sprintf("context: at most %d words", maxContextWords))
	}
	for _, c := range req.Context {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			p.context = append(p.context, c)
		}
	}
	p.engineThreshold = p.threshold
	if len(p.context) > 0 {
		p.engineThreshold = 0
	}
	adHoc, aerr := parseAdHoc(req.AdHocRecognizers)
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
		p.adHoc = append(p.adHoc, rec)
	}
	p.allow, aerr = parseAllowList(req.AllowList, req.AllowListMatch, req.RegexFlags)
	if aerr != nil {
		return nil, aerr
	}
	if req.RegexFlags != nil {
		// Validate even when no regex allow list uses them, so a bad
		// value is never accepted silently.
		if _, err := regexFlagPrefix(*req.RegexFlags); err != nil {
			return nil, newAPIError(http.StatusBadRequest, "regex_flags: "+err.Error())
		}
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
	return fmt.Sprintf("presidiocompat.adhoc.%d", i)
}

// analyzeText runs the live engine and the request's ad-hoc recognizers
// on one text and returns Presidio-shaped results in code-point offsets.
//
// Order: engine -> request-context boost -> ad-hoc recognizers (with
// their own context boost) -> entity filter -> allow list -> score
// threshold -> anonde's conflict resolution. The allow list and the
// threshold run before conflict resolution, as the native pipeline's
// threshold does: a finding dropped after resolution could take the
// overlapping finding it had displaced with it and leave that text
// unredacted.
func (s *server) analyzeText(ctx context.Context, text string, p *analyzePlan, span metrics.RequestSpan) ([]resultJSON, error) {
	cfg := analyzer.AnalysisConfig{
		Language:        p.language,
		Entities:        p.engineEntities,
		ScoreThreshold:  p.engineThreshold,
		RemoveConflicts: false, // resolved below, together with ad-hoc findings
		DisableNER:      s.deps.DisableNER,
	}
	start := time.Now()
	engineResults, err := s.deps.Analyzer.Analyze(ctx, text, cfg)
	span.AnalyzeDuration(s.deps.AnalyzerBackend, time.Since(start).Seconds())
	if err != nil {
		return nil, err
	}

	findings := make([]finding, 0, len(engineResults))
	for _, res := range engineResults {
		if res.Start < 0 || res.End > len(text) || res.Start > res.End {
			// Unmappable: fail closed rather than drop a finding.
			return nil, fmt.Errorf("engine returned an invalid span [%d,%d) for a %d-byte text", res.Start, res.End, len(text))
		}
		if res.Start == res.End {
			continue // covers no text
		}
		if p.want != nil && !p.want[strings.ToUpper(res.EntityType)] {
			continue
		}
		findings = append(findings, finding{res: res, display: res.RecognizerName, originalScore: res.Score})
	}
	s.applyRequestContext(text, findings, p)

	for i, rec := range p.adHoc {
		for _, m := range rec.analyze(text, p.context) {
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

	kept := findings[:0]
	for _, f := range findings {
		if f.res.Score <= 0 || f.res.Score < p.threshold {
			continue
		}
		if p.allow.allows(text[f.res.Start:f.res.End]) {
			continue
		}
		kept = append(kept, f)
	}

	// Conflict resolution runs on bare results; carry each finding's
	// metadata across by identity.
	type key struct {
		start, end int
		entity     string
		recognizer string
		score      float64
	}
	byKey := make(map[key]finding, len(kept))
	results := make([]analyzer.RecognizerResult, len(kept))
	for i, f := range kept {
		results[i] = f.res
		byKey[key{f.res.Start, f.res.End, f.res.EntityType, f.res.RecognizerName, f.res.Score}] = f
	}
	results = analyzer.RemoveConflictsWithCallback(results, func(winner, loser analyzer.RecognizerResult) {
		s.deps.Metrics.ConflictResolved(conflictKind(winner.RecognizerName), conflictKind(loser.RecognizerName))
	})

	spans := make([][2]int, len(results))
	for i, res := range results {
		spans[i] = [2]int{res.Start, res.End}
	}
	runeSpans := byteSpansToRunes(text, spans)
	out := make([]resultJSON, 0, len(results))
	for i, res := range results {
		f := byKey[key{res.Start, res.End, res.EntityType, res.RecognizerName, res.Score}]
		rj := resultJSON{
			Start:               runeSpans[i][0],
			End:                 runeSpans[i][1],
			EntityType:          res.EntityType,
			Score:               res.Score,
			RecognitionMetadata: map[string]string{"recognizer_name": f.display},
		}
		if p.explain {
			rj.AnalysisExplanation = f.explanation()
		}
		out = append(out, rj)
	}
	return out, nil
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
// is left alone.
func (s *server) applyRequestContext(text string, findings []finding, p *analyzePlan) {
	if len(p.context) == 0 || len(findings) == 0 {
		return
	}
	keywords := analyzer.CollectContextKeywords(s.engineCandidates(p))
	enh := analyzer.DefaultContextEnhancement()
	for i := range findings {
		f := &findings[i]
		kws := keywords[f.res.EntityType]
		if len(kws) == 0 {
			continue
		}
		lowered := make([]string, 0, len(kws))
		for _, k := range kws {
			if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
				lowered = append(lowered, k)
			}
		}
		word := supportiveWord(lowered, p.context)
		if word == "" {
			continue
		}
		// Re-run the engine's window check on this one finding: if it
		// would boost, the keyword is in the text window, so the engine
		// has boosted the finding already.
		probe := []analyzer.RecognizerResult{f.res}
		analyzer.EnhanceWithContext(text, probe, map[string][]string{f.res.EntityType: kws}, enh)
		if probe[0].Score != f.res.Score {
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
	if f.adHoc != nil {
		name, pattern, flags := f.adHoc.name, f.adHoc.regex, f.flags
		text := fmt.Sprintf("Detected by `%s` using pattern `%s`", f.display, name)
		e.PatternName, e.Pattern, e.RegexFlags, e.TextualExplanation = &name, &pattern, &flags, &text
	}
	return e
}
