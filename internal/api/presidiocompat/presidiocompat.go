// Package presidiocompat serves a REST surface compatible with Presidio's
// analyzer and anonymizer services. internal/api mounts it under /presidio/
// with the prefix stripped. It is stateless: no vault, store or tokens.
// Every route currently answers 501.
package presidiocompat

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

// Analyzer runs detection.
type Analyzer interface {
	Analyze(ctx context.Context, text string, cfg analyzer.AnalysisConfig) ([]analyzer.RecognizerResult, error)
}

// Deps is what the compat handlers read from the running server.
type Deps struct {
	// Analyzer is nil when SetPresidioCompat was never called; handlers must
	// then answer an error, never an empty result.
	Analyzer Analyzer

	// Recognizers snapshots the live registry at call time. New defaults it to nil.
	Recognizers func() []analyzer.EntityRecognizer

	// DefaultScoreThreshold applies when a request sends none.
	DefaultScoreThreshold float64

	// DisableNER is the NER-off default; Presidio's API has no per-request switch.
	DisableNER bool

	// Logger defaults to slog.Default().
	Logger *slog.Logger

	// Metrics is the server's Recorder; handlers should open a Request span
	// per call. Defaults to metrics.NewNoop().
	Metrics metrics.Recorder

	// AnalyzerBackend is the label passed to RequestSpan.AnalyzeDuration.
	AnalyzerBackend string

	// Ready is the /healthz signal. Defaults to true.
	Ready func() bool

	// RequestID returns the audit middleware's request id, or "".
	RequestID func(context.Context) string
}

func (d Deps) withDefaults() Deps {
	if d.Recognizers == nil {
		d.Recognizers = func() []analyzer.EntityRecognizer { return nil }
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Metrics == nil {
		d.Metrics = metrics.NewNoop()
	}
	if d.Ready == nil {
		d.Ready = func() bool { return true }
	}
	if d.RequestID == nil {
		d.RequestID = func(context.Context) string { return "" }
	}
	return d
}

// routes are relative to the mount point; /health serves both services.
var routes = []string{
	"POST /analyze",
	"GET /recognizers",
	"GET /supportedentities",
	"GET /health",
	"POST /anonymize",
	"POST /deanonymize",
	"GET /anonymizers",
	"GET /deanonymizers",
}

type server struct {
	deps Deps
}

// New returns the compat handler; paths are relative to the mount point.
func New(d Deps) http.Handler {
	s := &server{deps: d.withDefaults()}
	mux := http.NewServeMux()
	for _, pattern := range routes {
		mux.HandleFunc(pattern, s.notImplemented)
	}
	return mux
}

func (s *server) notImplemented(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotImplemented, "not implemented")
}

// writeError writes Presidio's {"error": "<message>"} body.
func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
