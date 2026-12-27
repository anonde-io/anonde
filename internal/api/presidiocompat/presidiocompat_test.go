package presidiocompat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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

// serve fails the test if h panics; no recover middleware at this level.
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

func TestNew_ServesEveryPresidioRoute(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		rec := serve(t, h, c.method, c.path, `{}`)
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status %d, route not registered", c.method, c.path, rec.Code)
		}
	}
}

func TestNew_ZeroDepsNeverPanics(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		for _, body := range []string{``, `{}`, `{"text":"John Smith","language":"en"}`, `not json`} {
			serve(t, h, c.method, c.path, body)
		}
	}
}

// A 2xx with no findings would claim the text is clean when nothing looked at it.
func TestNew_NilAnalyzerNeverReportsClean(t *testing.T) {
	h := New(Deps{})
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":"mail jane@example.com","language":"en"}`)
	if rec.Code < 400 {
		t.Fatalf("POST /analyze with nil Analyzer: status %d, want an error status", rec.Code)
	}
}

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

func TestUnknownPathAndWrongMethodAreJSON(t *testing.T) {
	h := New(Deps{})
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/nope", http.StatusNotFound},
		{http.MethodPost, "/nope", http.StatusNotFound},
		{http.MethodPost, "/analyze/", http.StatusNotFound},
		{http.MethodGet, "/analyze", http.StatusMethodNotAllowed},
		{http.MethodPost, "/health", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/anonymize", http.StatusMethodNotAllowed},
	} {
		rec := serve(t, h, c.method, c.path, "")
		if rec.Code != c.status {
			t.Errorf("%s %s: status %d, want %d", c.method, c.path, rec.Code, c.status)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s: Content-Type = %q, want application/json", c.method, c.path, ct)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Errorf("%s %s: body %q is not a JSON error", c.method, c.path, rec.Body.String())
		}
		if c.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") == "" {
			t.Errorf("%s %s: 405 without Allow", c.method, c.path)
		}
	}
	if rec := serve(t, h, http.MethodOptions, "/anonymize", ""); rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Allow"), "POST") {
		t.Errorf("OPTIONS /anonymize: %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
}
