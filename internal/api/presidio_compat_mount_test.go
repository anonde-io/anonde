package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/api/presidiocompat"
)

// presidioRoutes is the Presidio REST surface as a client addresses it.
var presidioRoutes = []struct{ method, path string }{
	{http.MethodPost, "/presidio/analyze"},
	{http.MethodGet, "/presidio/recognizers"},
	{http.MethodGet, "/presidio/supportedentities"},
	{http.MethodGet, "/presidio/health"},
	{http.MethodPost, "/presidio/anonymize"},
	{http.MethodPost, "/presidio/deanonymize"},
	{http.MethodGet, "/presidio/anonymizers"},
	{http.MethodGet, "/presidio/deanonymizers"},
}

// TestPresidioCompat_MountStripsPrefix checks every Presidio route reaches
// the compat handler with the /presidio prefix stripped.
func TestPresidioCompat_MountStripsPrefix(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	var seen []string
	srv.newPresidio = func(presidiocompat.Deps) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.Method+" "+r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		})
	}
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	for _, c := range presidioRoutes {
		req, err := http.NewRequest(c.method, ts.URL+c.path, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := c.method + " " + strings.TrimPrefix(c.path, "/presidio")
		if len(seen) == 0 || seen[len(seen)-1] != want {
			t.Fatalf("%s %s: handler saw %v, want last %q", c.method, c.path, seen, want)
		}
	}
}

// TestPresidioCompat_RoutesServedByCompatPackage checks, through the real
// Routes() stack and the real presidiocompat.New, that every Presidio
// route is routed (not 404 / 405). It asserts nothing about the answer
// itself, which belongs to the compat package.
func TestPresidioCompat_RoutesServedByCompatPackage(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	for _, c := range presidioRoutes {
		req, err := http.NewRequest(c.method, ts.URL+c.path, strings.NewReader(`{"text":"x","language":"en"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status %d, route not mounted", c.method, c.path, resp.StatusCode)
		}
	}
}

// TestPresidioCompat_ExistingRoutesUnaffected checks the mount does not
// shadow the routes that were there before it.
func TestPresidioCompat_ExistingRoutesUnaffected(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", resp.StatusCode)
	}

	resp, err = http.Post(ts.URL+"/v1/anonymizations", "application/json",
		strings.NewReader(`{"tenant_id":"acme","content":"mail jane@example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("/v1/anonymizations status = %d, want 200; body %s", resp.StatusCode, b)
	}
}

// TestPresidioCompat_DepsReachHandler proves what SetPresidioCompat is given
// arrives at the handler, and that the server fills Ready and RequestID
// from itself.
func TestPresidioCompat_DepsReachHandler(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	srv := NewHTTPServer(newTestService())
	srv.SetPresidioCompat(presidiocompat.Deps{
		Analyzer:              engine,
		Recognizers:           engine.Registry.All,
		DefaultScoreThreshold: 0.3,
	})

	var (
		got       presidiocompat.Deps
		seenPath  string
		seenReqID string
		seenReady bool
	)
	srv.newPresidio = func(d presidiocompat.Deps) http.Handler {
		got = d
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenPath = r.URL.Path
			seenReqID = d.RequestID(r.Context())
			seenReady = d.Ready()
			w.WriteHeader(http.StatusNoContent)
		})
	}
	srv.SetReady(false)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	if got.Analyzer != presidiocompat.Analyzer(engine) {
		t.Fatal("Analyzer did not reach the handler")
	}
	if n := len(got.Recognizers()); n == 0 || n != len(engine.Registry.All()) {
		t.Fatalf("Recognizers() = %d entries, want %d", n, len(engine.Registry.All()))
	}
	if got.DefaultScoreThreshold != 0.3 {
		t.Fatalf("DefaultScoreThreshold = %v", got.DefaultScoreThreshold)
	}

	resp, err := http.Post(ts.URL+"/presidio/analyze", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if seenPath != "/analyze" {
		t.Fatalf("handler saw path %q, want /analyze (prefix stripped)", seenPath)
	}
	if seenReady {
		t.Fatal("Ready() = true while the server is not ready")
	}
	if want := resp.Header.Get(requestIDHeader); seenReqID == "" || seenReqID != want {
		t.Fatalf("RequestID() = %q, want the audit id %q", seenReqID, want)
	}

	srv.SetReady(true)
	resp, err = http.Post(ts.URL+"/presidio/analyze", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !seenReady {
		t.Fatal("Ready() = false after SetReady(true)")
	}
}

// TestPresidioCompat_CallerReadyAndRequestIDWin checks the server only fills
// Ready and RequestID when the caller left them nil.
func TestPresidioCompat_CallerReadyAndRequestIDWin(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	srv.SetPresidioCompat(presidiocompat.Deps{
		Ready:     func() bool { return false },
		RequestID: func(context.Context) string { return "caller" },
	})
	var got presidiocompat.Deps
	srv.newPresidio = func(d presidiocompat.Deps) http.Handler {
		got = d
		return http.NotFoundHandler()
	}
	_ = srv.Routes()
	if got.Ready() {
		t.Fatal("caller's Ready replaced")
	}
	if got.RequestID(context.Background()) != "caller" {
		t.Fatal("caller's RequestID replaced")
	}
}

// TestPresidioCompat_UnwiredServerHasNilAnalyzer: an embedder that never
// calls SetPresidioCompat still gets the mount, with a nil Analyzer the
// handlers must refuse to run on.
func TestPresidioCompat_UnwiredServerHasNilAnalyzer(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	var got presidiocompat.Deps
	called := false
	srv.newPresidio = func(d presidiocompat.Deps) http.Handler {
		got, called = d, true
		return http.NotFoundHandler()
	}
	_ = srv.Routes()
	if !called {
		t.Fatal("compat handler not built")
	}
	if got.Analyzer != nil {
		t.Fatal("Analyzer set without SetPresidioCompat")
	}
	if got.Ready == nil || got.RequestID == nil {
		t.Fatal("server did not fill Ready / RequestID")
	}
}

// TestPresidioCompat_BodyCap proves /presidio/ sits behind the same
// request-body cap as /v1/: a handler reading an oversized body gets
// *http.MaxBytesError.
func TestPresidioCompat_BodyCap(t *testing.T) {
	srv := NewHTTPServer(newTestService())
	srv.SetMaxRequestBytes(64)

	var readErr error
	srv.newPresidio = func(presidiocompat.Deps) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusNoContent)
		})
	}
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/presidio/analyze", "application/json",
		strings.NewReader(`{"text":"`+strings.Repeat("a", 1024)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var mbe *http.MaxBytesError
	if !errors.As(readErr, &mbe) {
		t.Fatalf("read error = %v, want *http.MaxBytesError", readErr)
	}
	if mbe.Limit != 64 {
		t.Fatalf("limit = %d, want 64", mbe.Limit)
	}
}

// TestPresidioCompat_HealthNotAudited: /presidio/health is a probe target
// like /healthz, so it stays out of the audit log; other compat routes
// are audited.
func TestPresidioCompat_HealthNotAudited(t *testing.T) {
	buf := installCapturingLogger(t)
	srv := NewHTTPServer(newTestService())
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/presidio/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get(requestIDHeader); got != "" {
		t.Errorf("/presidio/health set %s = %q, want none", requestIDHeader, got)
	}
	if lines := buf.lines(); len(lines) != 0 {
		t.Errorf("/presidio/health emitted audit lines: %v", lines)
	}

	resp, err = http.Post(ts.URL+"/presidio/analyze", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get(requestIDHeader) == "" {
		t.Errorf("/presidio/analyze has no %s, want it audited", requestIDHeader)
	}
	if len(buf.lines()) == 0 {
		t.Error("/presidio/analyze emitted no audit lines")
	}
}

// Compile-time check: the live engine satisfies the compat Analyzer.
var _ presidiocompat.Analyzer = (*analyzer.AnalyzerEngine)(nil)
