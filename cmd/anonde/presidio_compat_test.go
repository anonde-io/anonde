package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/internal/api"
	"github.com/anonde-io/anonde/internal/api/presidiocompat"
	"github.com/anonde-io/anonde/internal/core"
	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/policy"
	"github.com/anonde-io/anonde/internal/store"
)

// TestPresidioCompatDeps_LiveEngine checks the compat surface is wired to
// the booted engine and the native API's defaults.
func TestPresidioCompatDeps_LiveEngine(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	// A real Recorder (a pointer), so the identity check below cannot pass
	// by two zero-size no-op values comparing equal.
	rec := metrics.New(prometheus.NewRegistry())
	d := presidioCompatDeps(engine, rec, "patterns")

	if d.Analyzer != presidiocompat.Analyzer(engine) {
		t.Fatal("Analyzer is not the booted engine")
	}
	if got, want := len(d.Recognizers()), len(engine.Registry.All()); got == 0 || got != want {
		t.Fatalf("Recognizers() = %d entries, want %d", got, want)
	}
	if d.DefaultScoreThreshold != 0.3 {
		t.Fatalf("DefaultScoreThreshold = %v, want 0.3", d.DefaultScoreThreshold)
	}
	if d.DisableNER {
		t.Fatal("DisableNER = true, want false (native API default)")
	}
	if d.Logger == nil {
		t.Fatal("Logger is nil")
	}
	if d.Metrics != rec {
		t.Fatal("Metrics is not the server's Recorder")
	}
	if d.AnalyzerBackend != "patterns" {
		t.Fatalf("AnalyzerBackend = %q, want patterns", d.AnalyzerBackend)
	}
}

// TestPresidioCompatDeps_RecognizersReadAtCallTime: a registry swapped in
// after wiring is the one the compat surface reads.
func TestPresidioCompatDeps_RecognizersReadAtCallTime(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	d := presidioCompatDeps(engine, metrics.NewNoop(), "patterns")

	engine.Registry = analyzer.NewRecognizerRegistry()
	if n := len(d.Recognizers()); n != 0 {
		t.Fatalf("Recognizers() = %d entries after the registry swap, want 0", n)
	}
}

// TestPresidioCompat_InsideConcurrencyBudget composes the handler the way
// main() does and checks /presidio/ is rejected once the budget is full,
// like every other route.
func TestPresidioCompat_InsideConcurrencyBudget(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	svc := core.NewService(engine, anonde.DefaultAnonymizerEngine(),
		store.NewMemoryVault(), store.NewMemoryStore(), &policy.Static{}, metrics.NewNoop())
	httpAPI := api.NewHTTPServer(svc)
	httpAPI.SetPresidioCompat(presidioCompatDeps(engine, metrics.NewNoop(), "patterns"))

	limiter := newConcurrencyLimiter(1)
	ts := httptest.NewServer(limiter.wrap(httpAPI.Routes()))
	defer ts.Close()

	limiter.sem <- struct{}{} // occupy the only slot
	resp, err := http.Get(ts.URL + "/presidio/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status with budget full = %d, want 429", resp.StatusCode)
	}

	<-limiter.sem // free it
	resp, err = http.Get(ts.URL + "/presidio/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusNotFound {
		t.Fatalf("status with budget free = %d, want the compat handler's answer", resp.StatusCode)
	}
}
