// Package presidiocompat serves a REST surface compatible with Presidio's
// analyzer and anonymizer services, so a tool that already talks to
// Presidio over REST can point its base URL at anonde instead.
//
// internal/api mounts the handler from New under /presidio/ with the
// prefix stripped, so the handler routes on /analyze, /anonymize, and so
// on. The mount shares the /v1/ request-body cap, and cmd/anonde wraps
// it in the same concurrency budget as every other route.
//
// The surface is stateless: it never writes to the vault or the store
// and never mints tokens.
//
// Current state: a skeleton. Every route answers
// 501 {"error":"not implemented"}.
package presidiocompat

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/metrics"
)

// Analyzer runs detection. *analyzer.AnalyzerEngine satisfies it.
type Analyzer interface {
	Analyze(ctx context.Context, text string, cfg analyzer.AnalysisConfig) ([]analyzer.RecognizerResult, error)
}

// Deps is everything the compat handlers read from the running server.
// cmd/anonde fills it from the engine it booted and passes it to
// api.HTTPServer.SetPresidioCompat.
type Deps struct {
	// Analyzer is the live engine: patterns-only or NER, whichever the
	// server booted. Nil when the HTTPServer was built without
	// SetPresidioCompat (an embedder or a test); handlers that need it
	// must then answer an error, never an empty result.
	Analyzer Analyzer

	// Recognizers returns a snapshot of the live recognizer registry,
	// read at call time. Backs /recognizers and /supportedentities.
	// New substitutes a func returning nil when it is unset.
	Recognizers func() []analyzer.EntityRecognizer

	// DefaultScoreThreshold is the server's default minimum score, used
	// when a request sends none. cmd/anonde sets 0.3, the native API's
	// default.
	DefaultScoreThreshold float64

	// DisableNER is the server's NER-off default. Presidio's API has no
	// per-request NER switch, so this decides whether compat requests
	// run model-backed recognizers. cmd/anonde sets false (run NER when
	// the backend has it), the native API's default.
	DisableNER bool

	// Logger receives the handlers' logs. New substitutes slog.Default()
	// when it is nil.
	Logger *slog.Logger

	// Metrics is the server's Recorder, the one core.Service records
	// request spans on (and that telemetry wraps). The engine already
	// records per-finding counters; handlers should open a Request span
	// per call so compat traffic shows up in request metrics too. New
	// substitutes metrics.NewNoop() when it is nil.
	Metrics metrics.Recorder

	// AnalyzerBackend names the booted backend ("patterns", "gliner",
	// "gliner-flat"), the label core.Service passes to
	// RequestSpan.AnalyzeDuration. Empty when unknown.
	AnalyzerBackend string

	// Ready reports whether the server's boot gates have passed (the
	// same signal as /healthz). api.HTTPServer fills it when unset; New
	// substitutes a func returning true when it is still nil.
	Ready func() bool

	// RequestID returns the request id the audit middleware assigned
	// (the X-Anonde-Request-Id response header), or "". api.HTTPServer
	// fills it when unset; New substitutes a func returning "" when it
	// is still nil.
	RequestID func(context.Context) string
}

// withDefaults returns d with every optional func and the logger set, so
// handlers never nil-check them.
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

// routes is the Presidio REST surface, relative to the mount point.
// Analyzer and anonymizer share one base URL; /health serves both.
var routes = []string{
	// Analyzer service.
	"POST /analyze",
	"GET /recognizers",
	"GET /supportedentities",
	"GET /health",
	// Anonymizer service.
	"POST /anonymize",
	"POST /deanonymize",
	"GET /anonymizers",
	"GET /deanonymizers",
}

type server struct {
	deps Deps
}

// New returns the compat handler. Paths are relative to the mount point:
// internal/api strips the /presidio prefix before calling it.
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

// writeError writes Presidio's error body shape, {"error": "<message>"}.
func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
