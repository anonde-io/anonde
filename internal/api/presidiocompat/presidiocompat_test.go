package presidiocompat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These tests pin only what holds for any implementation of the compat
// surface, so filling in a route never changes their expectations. The
// skeleton's 501 answers are covered by TestNew_ErrorsUsePresidioShape
// (every 501 must carry Presidio's error body), not by a 501 assertion.

// presidioRoutes is the Presidio REST surface, relative to the mount.
var presidioRoutes = []struct{ method, path string }{
	{http.MethodPost, "/analyze"},
	{http.MethodGet, "/recognizers"},
	{http.MethodGet, "/supportedentities"},
	{http.MethodGet, "/health"},
	{http.MethodPost, "/anonymize"},
	{http.MethodPost, "/deanonymize"},
	{http.MethodGet, "/anonymizers"},
	{http.MethodGet, "/deanonymizers"},
}

// serve runs one request against h and fails the test if h panics: there
// is no recover middleware at this level.
func serve(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("%s %s panicked: %v", method, path, p)
			}
		}()
		h.ServeHTTP(rec, req)
	}()
	return rec
}

// TestNew_ServesEveryPresidioRoute checks each Presidio route is routed
// (not 404 / 405), whatever it answers.
func TestNew_ServesEveryPresidioRoute(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		rec := serve(t, h, c.method, c.path, `{}`)
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status %d, route not registered", c.method, c.path, rec.Code)
		}
	}
}

// TestNew_ZeroDepsNeverPanics: every optional Deps field may be left
// unset, and a nil Analyzer must not crash a handler.
func TestNew_ZeroDepsNeverPanics(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		for _, body := range []string{``, `{}`, `{"text":"John Smith","language":"en"}`, `not json`} {
			serve(t, h, c.method, c.path, body)
		}
	}
}

// TestNew_NilAnalyzerNeverReportsClean: with no analyzer wired, /analyze
// must answer an error. A 2xx with no findings would tell the caller the
// text is clean when nothing looked at it.
func TestNew_NilAnalyzerNeverReportsClean(t *testing.T) {
	h := New(Deps{})
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":"mail jane@example.com","language":"en"}`)
	if rec.Code < 400 {
		t.Fatalf("POST /analyze with nil Analyzer: status %d, want an error status", rec.Code)
	}
}

// TestNew_ErrorsUsePresidioShape: any error answer from a Presidio route
// is JSON shaped like Presidio's, {"error": "<message>"}.
func TestNew_ErrorsUsePresidioShape(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		for _, body := range []string{`{}`, `not json`} {
			rec := serve(t, h, c.method, c.path, body)
			if rec.Code < 400 {
				continue
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s %s: error Content-Type = %q, want application/json", c.method, c.path, ct)
				continue
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Errorf("%s %s: error body %q is not JSON: %v", c.method, c.path, rec.Body.String(), err)
				continue
			}
			if msg, ok := got["error"].(string); !ok || msg == "" {
				t.Errorf("%s %s: error body %v has no non-empty \"error\" string", c.method, c.path, got)
			}
		}
	}
}
