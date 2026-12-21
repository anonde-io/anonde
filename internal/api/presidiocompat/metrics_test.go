package presidiocompat

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

// countingRecorder keeps every finding and conflict it is told about.
type countingRecorder struct {
	mu        sync.Mutex
	entities  []string // "TYPE/recognizer"
	conflicts int
}

func (r *countingRecorder) Request(op string) metrics.RequestSpan {
	return metrics.NewNoop().Request(op)
}
func (r *countingRecorder) VaultOp(string)      {}
func (r *countingRecorder) PolicyDenied(string) {}
func (r *countingRecorder) EntityDetected(entityType, recognizer string, _ float64) {
	r.mu.Lock()
	r.entities = append(r.entities, entityType+"/"+recognizer)
	r.mu.Unlock()
}
func (r *countingRecorder) ConflictResolved(string, string) {
	r.mu.Lock()
	r.conflicts++
	r.mu.Unlock()
}

// take returns and clears what was recorded.
func (r *countingRecorder) take() (entities []string, conflicts int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entities, conflicts = r.entities, r.conflicts
	r.entities, r.conflicts = nil, 0
	sort.Strings(entities)
	return entities, conflicts
}

// fixedRec reports one fixed substring of the text as entity.
type fixedRec struct {
	name, entity, sub string
	score             float64
}

func (f fixedRec) Name() string                 { return f.name }
func (f fixedRec) SupportedEntities() []string  { return []string{f.entity} }
func (f fixedRec) SupportedLanguages() []string { return []string{"*"} }
func (f fixedRec) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	i := strings.Index(text, f.sub)
	if i < 0 {
		return nil, nil
	}
	return []analyzer.RecognizerResult{{Start: i, End: i + len(f.sub), Score: f.score, EntityType: f.entity, RecognizerName: f.name}}, nil
}

func reported(out []resultJSON) []string {
	var got []string
	for _, r := range out {
		got = append(got, r.EntityType+"/"+r.RecognitionMetadata["recognizer_name"])
	}
	sort.Strings(got)
	return got
}

// TestAnalyze_RecordsEachFindingOnce: a request that needs the second,
// unresolved engine call (a regex allow list drops a finding) records
// every returned finding exactly once and every conflict once, the same
// as a request that needs one call. The engine used to record both
// calls' findings, and its own conflicts on top of mergeFindings'.
func TestAnalyze_RecordsEachFindingOnce(t *testing.T) {
	reg := analyzer.NewRecognizerRegistry()
	reg.Add(
		fixedRec{"TestPersonRecognizer", "PERSON", "Alpha Beta", 0.9},
		fixedRec{"TestPlaceRecognizer", "LOCATION", "Beta Gamma", 0.5},
		fixedRec{"TestCodeRecognizer", "CODE", "foo123", 0.8},
	)
	engine := analyzer.NewAnalyzerEngine(reg)
	rec := &countingRecorder{}
	engine.SetMetrics(rec) // as cmd/anonde wires it
	h := New(Deps{Analyzer: engine, DefaultScoreThreshold: 0.3, Metrics: rec})
	text := "Alpha Beta Gamma foo123 rest"

	one := analyzeOK(t, h, map[string]any{"text": text, "language": "en"})
	got, oneConflicts := rec.take()
	if want := reported(one); len(want) == 0 || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("single call: recorded %v, want the returned findings %v", got, want)
	}

	two := analyzeOK(t, h, map[string]any{"text": text, "language": "en",
		"allow_list": []string{"^foo"}, "allow_list_match": "regex"})
	got, twoConflicts := rec.take()
	if want := reported(two); len(want) == 0 || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("two calls: recorded %v, want the returned findings %v", got, want)
	}
	for _, r := range two {
		if r.EntityType == "CODE" {
			t.Fatalf("allowed finding returned: %+v", two)
		}
	}
	if oneConflicts < 1 || twoConflicts != oneConflicts {
		t.Fatalf("conflicts recorded: %d with one engine call, %d with two; want the same, at least 1", oneConflicts, twoConflicts)
	}
}

// TestAnalyze_AdHocFindingsRecordedAsCustom: an ad-hoc recognizer's
// request-chosen entity and recognizer names never become metric labels
// (nor, through the telemetry tee, heartbeat keys).
func TestAnalyze_AdHocFindingsRecordedAsCustom(t *testing.T) {
	rec := &countingRecorder{}
	d := realDeps()
	d.Metrics = rec
	d.Analyzer.(*analyzer.AnalyzerEngine).SetMetrics(rec)
	out := analyzeOK(t, New(d), map[string]any{
		"text":     "Projekt Nordlicht, mail jane@example.com",
		"language": "en",
		"ad_hoc_recognizers": []map[string]any{{
			"name": "Acme codename", "supported_language": "en", "supported_entity": "ACME_PROJECT",
			"patterns": []map[string]any{{"name": "codename", "regex": `\bNordlicht\b`, "score": 0.9}},
		}},
	})
	if _, ok := findResult(out, "ACME_PROJECT"); !ok {
		t.Fatalf("ad-hoc finding missing: %+v", out)
	}
	got, _ := rec.take()
	custom := metrics.CustomEntityType + "/" + adHocMetricsRecognizer
	var sawCustom, sawEmail bool
	for _, e := range got {
		if strings.Contains(e, "ACME") || strings.Contains(e, "Acme") || strings.Contains(e, "adhoc") {
			t.Fatalf("a request-chosen name reached the recorder: %v", got)
		}
		sawCustom = sawCustom || e == custom
		sawEmail = sawEmail || e == "EMAIL_ADDRESS/EmailRecognizer"
	}
	if !sawCustom || !sawEmail || len(got) != len(out) {
		t.Fatalf("recorded %v for results %v; want %s and the email, once each", got, reported(out), custom)
	}
}

// TestAnalyze_TextNormalizationFollowsDeps: Deps.DisableTextNormalization
// reaches the engine, so ANONDE_TEXT_NORMALIZATION=off applies to
// /presidio/ as it does to the native API.
func TestAnalyze_TextNormalizationFollowsDeps(t *testing.T) {
	text := "Write to jane.doe\u200B@example.com today"
	for _, disable := range []bool{false, true} {
		d := realDeps()
		d.DisableTextNormalization = disable
		out := analyzeOK(t, New(d), map[string]any{"text": text, "language": "en"})
		r, ok := findResult(out, "EMAIL_ADDRESS")
		found := ok && string([]rune(text)[r.Start:r.End]) == "jane.doe\u200B@example.com"
		if found == disable {
			t.Fatalf("DisableTextNormalization=%v: EMAIL_ADDRESS over the whole address = %v; results %+v", disable, found, out)
		}
	}
	f := &fakeAnalyzer{}
	analyzeOK(t, New(Deps{Analyzer: f, DisableTextNormalization: true}), map[string]any{"text": "x", "language": "en"})
	if !f.lastCfg(t).DisableTextNormalization {
		t.Fatal("DisableTextNormalization not passed to the analyzer")
	}
}

// TestAnalyze_UUIDReported: the compat surface reports a UUID like any
// other finding. It never mints tokens (TestStateless_*); the detect-only
// UUID default applies to the native API's anonymizer, while /anonymize
// applies whatever operator the caller chose, as Presidio does.
func TestAnalyze_UUIDReported(t *testing.T) {
	const id = "c0ffee42-beef-4cab-8dad-0badcafe0bad"
	text := "request " + id + " failed"
	out := analyzeOK(t, New(realDeps()), map[string]any{"text": text, "language": "en"})
	r, ok := findResult(out, "UUID")
	if !ok || string([]rune(text)[r.Start:r.End]) != id {
		t.Fatalf("UUID not reported over %q: %+v", id, out)
	}
}
