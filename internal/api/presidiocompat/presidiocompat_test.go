package presidiocompat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// countingAnalyzer records calls so the skeleton test can prove no route
// runs detection yet.
type countingAnalyzer struct{ calls int }

func (c *countingAnalyzer) Analyze(context.Context, string, analyzer.AnalysisConfig) ([]analyzer.RecognizerResult, error) {
	c.calls++
	return nil, nil
}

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

// TestSkeleton_EveryRouteAnswers501 is the skeleton's contract and the one
// test here meant to change: as each route is implemented, it leaves this
// test (delete its row from the loop, or the whole test once all are done)
// and gets its own golden test. Nothing outside this package asserts 501.
func TestSkeleton_EveryRouteAnswers501(t *testing.T) {
	an := &countingAnalyzer{}
	h := New(Deps{Analyzer: an})

	for _, c := range presidioRoutes {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(`{"text":"John Smith","language":"en"}`))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotImplemented {
				t.Fatalf("status = %d, want 501", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
			}
			if got["error"] != "not implemented" || len(got) != 1 {
				t.Fatalf("body = %v, want {\"error\":\"not implemented\"}", got)
			}
		})
	}
	if an.calls != 0 {
		t.Fatalf("skeleton ran the analyzer %d times, want 0", an.calls)
	}
}

// TestNew_ServesEveryPresidioRoute checks each Presidio route is routed
// (not 404 / 405), whatever it answers.
func TestNew_ServesEveryPresidioRoute(t *testing.T) {
	h := New(Deps{})
	for _, c := range presidioRoutes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, strings.NewReader(`{}`)))
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status %d, route not registered", c.method, c.path, rec.Code)
		}
	}
}

func TestSkeleton_UnknownPathAndWrongMethod(t *testing.T) {
	h := New(Deps{})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown path: status = %d, want 404", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/analyze", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /analyze: status = %d, want 405", rec.Code)
	}
}

func TestDeps_WithDefaultsFillsOptionalFields(t *testing.T) {
	d := Deps{}.withDefaults()
	if d.Logger == nil {
		t.Fatal("Logger not defaulted")
	}
	if d.Recognizers == nil || d.Recognizers() != nil {
		t.Fatal("Recognizers not defaulted to a nil-returning func")
	}
	if d.Ready == nil || !d.Ready() {
		t.Fatal("Ready not defaulted to a true-returning func")
	}
	if d.RequestID == nil || d.RequestID(context.Background()) != "" {
		t.Fatal("RequestID not defaulted to an empty-returning func")
	}
	if d.Analyzer != nil {
		t.Fatal("Analyzer must stay nil when unset")
	}
}

func TestDeps_WithDefaultsKeepsCallerValues(t *testing.T) {
	an := &countingAnalyzer{}
	d := Deps{
		Analyzer:              an,
		Recognizers:           func() []analyzer.EntityRecognizer { return make([]analyzer.EntityRecognizer, 2) },
		DefaultScoreThreshold: 0.3,
		DisableNER:            true,
		Ready:                 func() bool { return false },
		RequestID:             func(context.Context) string { return "rid" },
	}.withDefaults()

	if d.Analyzer != Analyzer(an) {
		t.Fatal("Analyzer replaced")
	}
	if len(d.Recognizers()) != 2 {
		t.Fatal("Recognizers replaced")
	}
	if d.DefaultScoreThreshold != 0.3 || !d.DisableNER {
		t.Fatal("scalar defaults changed")
	}
	if d.Ready() {
		t.Fatal("Ready replaced")
	}
	if d.RequestID(context.Background()) != "rid" {
		t.Fatal("RequestID replaced")
	}
}
