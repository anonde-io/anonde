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
// and never mints tokens. Package imports are pinned by a test so it
// cannot start to.
//
// Offsets on the wire are Unicode code points (Python str indices), as
// Presidio's are; see offsets.go. The supported-field matrix and every
// deliberate difference from Presidio is in docs/PRESIDIO_COMPAT.md.
package presidiocompat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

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
	//
	// When it is an *analyzer.AnalyzerEngine, /analyze runs it through a
	// per-call view of the same registry that does not record per-finding
	// metrics: the handler records each finding it returns exactly once
	// on Metrics (see analyzeText), however many engine calls a request
	// needs.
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

	// DisableTextNormalization turns off the analyzer's zero-width /
	// full-width text normalization for compat requests, like the
	// native API. cmd/anonde sets it from ANONDE_TEXT_NORMALIZATION
	// (default: normalization on).
	DisableTextNormalization bool

	// Logger receives the handlers' logs. New substitutes slog.Default()
	// when it is nil.
	Logger *slog.Logger

	// Metrics is the server's Recorder, the one core.Service records
	// request spans on (and that telemetry wraps). Handlers open a
	// Request span per call and /analyze records every finding it
	// returns once, with the engine's conflict counts; findings of
	// ad-hoc recognizers are recorded as metrics.CustomEntityType so a
	// request cannot create label values. New substitutes
	// metrics.NewNoop() when it is nil.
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

// server holds the handlers. It routes itself rather than using
// http.ServeMux so that unknown paths and wrong methods answer Presidio's
// JSON error shape, not the mux's plain-text 404 / 405.
type server struct {
	deps Deps
	// rand supplies AES IVs and per-entity hash salts. crypto/rand in
	// production; tests substitute a deterministic stream to compare
	// against vectors generated by real Presidio.
	rand io.Reader
	// regexBudget is the time a request may spend in request-supplied
	// regexes and context words (regexTimeBudget; tests shorten it).
	regexBudget time.Duration
	// routes maps path -> method -> handler, relative to the mount.
	routes map[string]map[string]http.HandlerFunc
}

// New returns the compat handler. Paths are relative to the mount point:
// internal/api strips the /presidio prefix before calling it.
func New(d Deps) http.Handler {
	return newServer(d)
}

func newServer(d Deps) *server {
	s := &server{deps: d.withDefaults(), rand: rand.Reader, regexBudget: regexTimeBudget}
	s.routes = map[string]map[string]http.HandlerFunc{
		// Analyzer service.
		"/analyze":           {http.MethodPost: s.handleAnalyze},
		"/recognizers":       {http.MethodGet: s.handleRecognizers},
		"/supportedentities": {http.MethodGet: s.handleSupportedEntities},
		// Shared by both services.
		"/health": {http.MethodGet: s.handleHealth},
		// Anonymizer service.
		"/anonymize":     {http.MethodPost: s.handleAnonymize},
		"/deanonymize":   {http.MethodPost: s.handleDeanonymize},
		"/anonymizers":   {http.MethodGet: s.handleAnonymizers},
		"/deanonymizers": {http.MethodGet: s.handleDeanonymizers},
	}
	return s
}

// ServeHTTP routes on the exact path. HEAD is served by the GET handler
// (net/http drops the body), OPTIONS answers the Allow list, anything
// else unknown is a JSON 404 / 405.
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

// handleHealth mirrors Presidio's probe: 200 text/plain while the server
// is ready. Before the boot gates pass it answers 503 with the JSON error
// shape, so health-gated routing holds traffic off a booting instance.
func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	if !s.deps.Ready() {
		writeError(w, http.StatusServiceUnavailable, "anonde is starting")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "anonde Presidio-compatible service is up")
}

// apiError is a handler failure with the HTTP status to answer.
type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func newAPIError(status int, msg string) *apiError {
	return &apiError{status: status, msg: msg}
}

// writeError writes Presidio's error body shape, {"error": "<message>"}.
func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// writeJSON writes v as a JSON response body. It returns the number of
// bytes written, for the request span.
func writeJSON(w http.ResponseWriter, status int, v any) int {
	// No HTML escaping: replace's default "<ENTITY_TYPE>" reads as
	// Presidio prints it, not as \u003cENTITY_TYPE\u003e.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		// Only reachable with a non-marshalable value, a programming
		// error; never answer a half-written body.
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return 0
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	n, _ := w.Write(body)
	return n
}

// decodeBody decodes the JSON request body into dst. typeStatus is the
// status for a well-formed body with a wrongly typed field (Presidio's
// analyzer answers 400 there, its anonymizer 422). An oversize body is
// 413, anything that is not one JSON object is 400.
func decodeBody(r *http.Request, dst any, typeStatus int) *apiError {
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(dst)
	if err == nil {
		// Exactly one JSON value: trailing data means the body was not
		// the JSON document the caller meant to send.
		if dec.Decode(&struct{}{}) != io.EOF {
			return newAPIError(http.StatusBadRequest, "Invalid request json")
		}
		return nil
	}
	var maxErr *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &maxErr):
		return newAPIError(http.StatusRequestEntityTooLarge, "Request body too large")
	case errors.As(err, &typeErr):
		field := typeErr.Field
		if field == "" {
			return newAPIError(http.StatusBadRequest, "Invalid request json")
		}
		return newAPIError(typeStatus, "Invalid input, invalid type for "+field)
	default:
		return newAPIError(http.StatusBadRequest, "Invalid request json")
	}
}

// logFailure logs a 5xx with the audit request id. Request bodies are
// never logged: they carry the PII this surface exists to protect.
func (s *server) logFailure(r *http.Request, route string, err error, attrs ...any) {
	args := append([]any{
		"route", route,
		"request_id", s.deps.RequestID(r.Context()),
		"error", err,
	}, attrs...)
	s.deps.Logger.Error("presidiocompat: request failed", args...)
}
