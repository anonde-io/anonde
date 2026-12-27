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
	"sort"
	"strings"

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

// server holds the handlers and routes itself, so unknown paths and wrong
// methods answer Presidio's JSON error shape, not the mux's plain text.
type server struct {
	deps   Deps
	routes map[string]map[string]http.HandlerFunc
}

// New returns the compat handler; paths are relative to the mount point and
// /health serves both services.
func New(d Deps) http.Handler {
	s := &server{deps: d.withDefaults()}
	s.routes = map[string]map[string]http.HandlerFunc{
		"/analyze":           {http.MethodPost: s.notImplemented},
		"/recognizers":       {http.MethodGet: s.notImplemented},
		"/supportedentities": {http.MethodGet: s.notImplemented},
		"/health":            {http.MethodGet: s.notImplemented},
		"/anonymize":         {http.MethodPost: s.notImplemented},
		"/deanonymize":       {http.MethodPost: s.notImplemented},
		"/anonymizers":       {http.MethodGet: s.notImplemented},
		"/deanonymizers":     {http.MethodGet: s.notImplemented},
	}
	return s
}

// ServeHTTP routes on the exact path: HEAD uses the GET handler, OPTIONS
// answers Allow, anything else unknown is a JSON 404 / 405.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	methods, ok := s.routes[r.URL.Path]
	if !ok {
		writeError(w, http.StatusNotFound, "The requested URL was not found on this server.")
		return
	}
	h, ok := methods[r.Method]
	if !ok && r.Method == http.MethodHead {
		h, ok = methods[http.MethodGet]
	}
	if ok {
		h(w, r)
		return
	}
	w.Header().Set("Allow", allowHeader(methods))
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeError(w, http.StatusMethodNotAllowed, "The method is not allowed for the requested URL.")
}

func allowHeader(methods map[string]http.HandlerFunc) string {
	names := make([]string, 0, len(methods)+2)
	for m := range methods {
		names = append(names, m)
		if m == http.MethodGet {
			names = append(names, http.MethodHead)
		}
	}
	names = append(names, http.MethodOptions)
	sort.Strings(names)
	return strings.Join(names, ", ")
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
