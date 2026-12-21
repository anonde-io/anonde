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

// Limits on the per-request allow_list / deny_list. Each deny entry costs
// one case-insensitive scan of every analyzed segment, so the entry cap
// bounds CPU; the number of hits, and with it memory, is capped
// separately by content.MaxDenyListHits. Both lists share the limits so
// callers have one rule to remember.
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

// analysisConfigFor builds the AnalysisConfig for one request, plus the
// request's deny-list matcher (nil when it has no deny terms). Deny terms
// are deliberately NOT put in cfg.DenyList: content.AnalyzeWithDenyList
// matches them with exact offsets and merges them without shrinking any
// finding (see internal/content/denylist.go).
//
// Language resolution: an explicit request value wins. Otherwise
// auto-detect from the document's analyzable text, and fall back to the
// configured default only when detection returns "" (very short or
// stopword-free input). A zero ScoreThreshold means the service default.
func (s *Service) analysisConfigFor(o analyzerOverrides, analyzable string) (analyzer.AnalysisConfig, *content.DenyListMatcher) {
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
		// Server-wide (ANONDE_TEXT_NORMALIZATION), never per request.
		DisableTextNormalization: s.disableTextNormalization,
	}
	if o.ScoreThreshold == 0 {
		cfg.ScoreThreshold = s.defaultScore
	}
	return cfg, content.NewDenyListMatcher(o.DenyList, o.AllowList)
}

// Analyze runs detection only. The analyzer sees exactly what Ingest
// would hand it for the same content and options (same segmenting, same
// ANSI strip and UTF-8 repair, same deny-list merge, same adjacent
// same-type merge), so the spans are the ones Ingest reports; Ingest
// tokenizes all of them except detect-only types (UUID, see
// detectOnlyEntityTypes). It never reads or writes the vault or the store
// and never mints a token.
//
// Unlike Ingest, whose offsets are approximate past a JSON escape or an
// ANSI sequence (see the Finding message), Analyze maps every span back
// to EXACT byte offsets in req.Content: through the ANSI strip, the UTF-8
// repair, JSON string unescaping and the per-line split. A span that
// starts or ends inside an escape is widened to cover all of it, never
// narrowed, so slicing req.Content by the returned offsets always covers
// the detected text.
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

	cfg, deny := s.analysisConfigFor(analyzerOverrides{
		Language:       req.Language,
		Entities:       req.Entities,
		ScoreThreshold: req.ScoreThreshold,
		DisableNER:     req.DisableNER,
		AllowList:      req.AllowList,
		DenyList:       req.DenyList,
	}, req.Content)

	findings := make([]analyzer.RecognizerResult, 0, 16)
	// analyzeValue analyzes one segment (the whole text, a decoded JSON
	// leaf, or one cleaned log line) the way Ingest's anonymizeText does,
	// then maps every span through toDoc (segment offsets → req.Content
	// offsets).
	analyzeValue := func(value string, toDoc content.OffsetChain) error {
		stripped, stripMap := content.StripANSIMapped(value)
		input, repairMap := content.SanitizeUTF8Mapped(stripped)
		if strings.TrimSpace(input) == "" {
			return nil
		}
		anlStart := time.Now()
		local, err := content.AnalyzeWithDenyList(ctx, s.analyzer, input, cfg, deny)
		span.AnalyzeDuration(s.versionInfo.AnalyzerBackend, time.Since(anlStart).Seconds())
		if err != nil {
			return fmt.Errorf("analyze content: %w", err)
		}
		local = anonymizer.MergeAdjacentSameType(local, input)
		chain := append(content.OffsetChain{repairMap, stripMap}, toDoc...)
		for _, f := range local {
			f.Start, f.End = chain.Span(f.Start, f.End)
			findings = append(findings, f)
		}
		return nil
	}
	// jsonLeaves analyzes every string leaf of doc, a JSON document whose
	// own offsets map to req.Content through docChain. It includes values
	// a later duplicate key shadows: Ingest drops those from its output,
	// but they are still in the submitted bytes the caller asked about.
	jsonLeaves := func(doc string, docChain content.OffsetChain) error {
		return content.VisitAllJSONStringLeaves(doc, func(value string, leafBase int) error {
			decoded, leafMap, err := content.DecodeJSONStringMapped(doc, leafBase)
			if err != nil || decoded != value {
				return fmt.Errorf("analyze content: cannot map offsets of JSON string at byte %d", leafBase)
			}
			return analyzeValue(value, append(content.OffsetChain{leafMap}, docChain...))
		})
	}
	// lineChain recovers the raw line TransformLinesAt cleaned and returns
	// the map from the cleaned line back to req.Content.
	lineChain := func(cleaned string, lineStart int) (content.OffsetChain, error) {
		raw := req.Content[lineStart:]
		if nl := strings.IndexByte(raw, '\n'); nl >= 0 {
			raw = raw[:nl]
		}
		stripped, stripMap := content.StripANSIMapped(raw)
		repaired, repairMap := content.SanitizeUTF8Mapped(stripped)
		if repaired != cleaned {
			return nil, fmt.Errorf("analyze content: cannot map offsets of the line at byte %d", lineStart)
		}
		return content.OffsetChain{repairMap, stripMap, content.ShiftMap(lineStart)}, nil
	}
	textLine := func(line string, lineStart int) (string, error) {
		toDoc, err := lineChain(line, lineStart)
		if err != nil {
			return "", err
		}
		return line, analyzeValue(line, toDoc)
	}
	jsonLine := func(line string, lineStart int) (string, error) {
		toDoc, err := lineChain(line, lineStart)
		if err != nil {
			return "", err
		}
		return line, jsonLeaves(line, toDoc)
	}

	switch format {
	case content.FormatText:
		err = analyzeValue(req.Content, nil)
	case content.FormatJSON:
		err = jsonLeaves(req.Content, nil)
	case content.FormatNDJSON:
		_, err = content.TransformLinesAt(req.Content, true, jsonLine, textLine)
	case content.FormatLogs:
		_, err = content.TransformLinesAt(req.Content, false, jsonLine, textLine)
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
