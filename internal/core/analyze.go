package core

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/anonymizer"
	"github.com/anonde-io/anonde/internal/content"
)

// Limits on the per-request allow_list / deny_list. The deny list costs
// one case-insensitive scan of every analyzed segment per entry, so the
// entry cap bounds that work; at 256 entries a 10 MiB body (the default
// MAX_CONTENT_BYTES) costs well under a second of scanning. Both lists
// share the limits so callers have one rule to remember.
const (
	// MaxListEntries is the most entries one allow_list or deny_list may hold.
	MaxListEntries = 256
	// MaxListTermBytes is the longest a single allow_list / deny_list entry
	// may be, in bytes.
	MaxListTermBytes = 256
)

// validateTermLists enforces MaxListEntries / MaxListTermBytes on both
// lists. Every transport and the PDF path call it before any analysis
// runs, so an oversize list fails fast with a validation error
// (InvalidArgument / HTTP 400) instead of doing the work.
func validateTermLists(allow, deny []string) error {
	if err := validateTermList("allow_list", allow); err != nil {
		return err
	}
	return validateTermList("deny_list", deny)
}

func validateTermList(name string, terms []string) error {
	if len(terms) > MaxListEntries {
		return fmt.Errorf("%s has %d entries; at most %d are allowed", name, len(terms), MaxListEntries)
	}
	for i, term := range terms {
		if len(term) > MaxListTermBytes {
			return fmt.Errorf("%s[%d] is %d bytes; at most %d are allowed", name, i, len(term), MaxListTermBytes)
		}
	}
	return nil
}

// analyzerOverrides is the per-request analyzer knob set shared by
// Ingest, Synthesize and Analyze.
type analyzerOverrides struct {
	Language       string
	Entities       []string
	ScoreThreshold float64
	DisableNER     bool
	AllowList      []string
	DenyList       []string
}

// analysisConfigFor builds the AnalysisConfig for one request.
//
// Language resolution: an explicit request value wins. Otherwise
// auto-detect from the document's analyzable text, and fall back to the
// configured default only when detection returns "" (very short or
// stopword-free input). A zero ScoreThreshold means the service default.
func (s *Service) analysisConfigFor(o analyzerOverrides, analyzable string) analyzer.AnalysisConfig {
	lang := o.Language
	if lang == "" {
		lang = content.DetectLanguage(analyzable)
	}
	if lang == "" {
		lang = s.defaultLang
	}
	cfg := analyzer.AnalysisConfig{
		Language:        lang,
		ScoreThreshold:  o.ScoreThreshold,
		RemoveConflicts: true,
		Entities:        o.Entities,
		DisableNER:      o.DisableNER,
		AllowList:       o.AllowList,
		DenyList:        o.DenyList,
	}
	if o.ScoreThreshold == 0 {
		cfg.ScoreThreshold = s.defaultScore
	}
	return cfg
}

// Analyze runs detection only. It returns the findings Ingest would
// tokenize for the same content and options (same segmenting, same
// sanitizing, same adjacent same-type merge, same document-relative
// offsets) but never reads or writes the vault or the store and never
// mints a token.
func (s *Service) Analyze(ctx context.Context, req AnalyzeRequest) (_ *AnalyzeResponse, err error) {
	span := s.metrics.Request("analyze")
	span.BytesIn(len(req.Content))
	defer func() { span.Done(statusFromErr(err)) }()
	if s.analyzer == nil {
		return nil, fmt.Errorf("analyzer not configured")
	}
	if req.Content == "" {
		return nil, fmt.Errorf("content is required")
	}
	if err := validateTermLists(req.AllowList, req.DenyList); err != nil {
		return nil, err
	}
	format := content.NormalizeFormat(req.ContentFormat)
	if format == "" {
		return nil, fmt.Errorf("unsupported content_format %q", req.ContentFormat)
	}
	if format == content.FormatPDF {
		return nil, fmt.Errorf("content_format %q is not supported for analysis; send PDFs to POST /v1/anonymizations/pdf", req.ContentFormat)
	}
	if format == content.FormatAuto {
		format = content.ResolveAutoFormat(req.Content)
	}

	cfg := s.analysisConfigFor(analyzerOverrides{
		Language:       req.Language,
		Entities:       req.Entities,
		ScoreThreshold: req.ScoreThreshold,
		DisableNER:     req.DisableNER,
		AllowList:      req.AllowList,
		DenyList:       req.DenyList,
	}, req.Content)

	findings := make([]analyzer.RecognizerResult, 0, 16)
	// analyzeSegment mirrors Ingest's anonymizeText up to (and including)
	// the adjacent same-type merge, then shifts the segment-local offsets
	// by base so they are relative to the submitted document.
	analyzeSegment := func(input string, base int) error {
		input = content.SanitizeUTF8(content.StripANSI(input))
		if strings.TrimSpace(input) == "" {
			return nil
		}
		if err := content.CheckDenyListPlacement(input, cfg.DenyList); err != nil {
			return err
		}
		anlStart := time.Now()
		local, err := s.analyzer.Analyze(ctx, input, cfg)
		span.AnalyzeDuration(s.versionInfo.AnalyzerBackend, time.Since(anlStart).Seconds())
		if err != nil {
			return fmt.Errorf("analyze content: %w", err)
		}
		local = anonymizer.MergeAdjacentSameType(local, input)
		for _, f := range local {
			f.Start += base
			f.End += base
			findings = append(findings, f)
		}
		return nil
	}
	// The Transform* walkers are reused for their segmenting and offset
	// bookkeeping; returning each segment unchanged keeps them read-only.
	segmentFn := func(value string, base int) (string, error) {
		return value, analyzeSegment(value, base)
	}
	jsonDocFn := func(line string, lineBase int) (string, error) {
		return content.TransformJSONStringLeavesAt(line, func(value string, leafBase int) (string, error) {
			return segmentFn(value, lineBase+leafBase)
		})
	}

	switch format {
	case content.FormatText:
		err = analyzeSegment(req.Content, 0)
	case content.FormatJSON:
		_, err = content.TransformJSONStringLeavesAt(req.Content, segmentFn)
	case content.FormatNDJSON:
		_, err = content.TransformLinesAt(req.Content, true, jsonDocFn, segmentFn)
	case content.FormatLogs:
		_, err = content.TransformLinesAt(req.Content, false, jsonDocFn, segmentFn)
	default:
		return nil, fmt.Errorf("unsupported content_format %q", req.ContentFormat)
	}
	if err != nil {
		return nil, err
	}

	return &AnalyzeResponse{
		Findings:      findings,
		Language:      cfg.Language,
		ContentFormat: format,
	}, nil
}

// ListEntities reports what the live analyzer can detect, read from its
// recognizer registry on every call so recognizers added by any build
// variant or at runtime show up without a code change. language, when
// set, keeps only recognizers that run for that language (exact match,
// the same rule Analyze applies) plus the language-agnostic "*" ones.
func (s *Service) ListEntities(_ context.Context, language string) (_ EntityCatalog, err error) {
	span := s.metrics.Request("list_entities")
	defer func() { span.Done(statusFromErr(err)) }()
	if s.analyzer == nil || s.analyzer.Registry == nil {
		return EntityCatalog{}, fmt.Errorf("analyzer not configured")
	}
	var recs []analyzer.EntityRecognizer
	if language == "" {
		recs = s.analyzer.Registry.All()
	} else {
		recs = s.analyzer.Registry.GetByLanguage(language)
	}

	type recognizerSets struct {
		entities  map[string]struct{}
		languages map[string]struct{}
	}
	byName := map[string]*recognizerSets{}
	byEntity := map[string]map[string]struct{}{}
	for _, rec := range recs {
		name := rec.Name()
		sets := byName[name]
		if sets == nil {
			sets = &recognizerSets{entities: map[string]struct{}{}, languages: map[string]struct{}{}}
			byName[name] = sets
		}
		for _, lang := range rec.SupportedLanguages() {
			sets.languages[lang] = struct{}{}
		}
		for _, entity := range rec.SupportedEntities() {
			if entity == "" {
				continue
			}
			sets.entities[entity] = struct{}{}
			names := byEntity[entity]
			if names == nil {
				names = map[string]struct{}{}
				byEntity[entity] = names
			}
			names[name] = struct{}{}
		}
	}

	catalog := EntityCatalog{
		Entities:    make([]EntityInfo, 0, len(byEntity)),
		Recognizers: make([]RecognizerInfo, 0, len(byName)),
	}
	for _, entity := range sortedKeys(byEntity) {
		catalog.Entities = append(catalog.Entities, EntityInfo{
			EntityType:  entity,
			Recognizers: sortedSet(byEntity[entity]),
		})
	}
	for _, name := range sortedKeys(byName) {
		catalog.Recognizers = append(catalog.Recognizers, RecognizerInfo{
			Name:               name,
			SupportedEntities:  sortedSet(byName[name].entities),
			SupportedLanguages: sortedSet(byName[name].languages),
		})
	}
	return catalog, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedSet(m map[string]struct{}) []string {
	return sortedKeys(m)
}
