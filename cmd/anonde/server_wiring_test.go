package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/config"
	"github.com/anonde-io/anonde/internal/api"
	"github.com/anonde-io/anonde/internal/core"
	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/policy"
	"github.com/anonde-io/anonde/internal/store"
	"github.com/anonde-io/anonde/internal/telemetry"
)

func TestTextNormalizationFromEnv(t *testing.T) {
	cases := map[string]bool{
		"":        true, // unset: on
		"on":      true,
		"1":       true,
		"true":    true,
		"off":     false,
		"OFF":     false,
		" off ":   false,
		"0":       false,
		"false":   false,
		"False":   false,
		"perhaps": true, // unrecognised: logged, stays on
	}
	for raw, want := range cases {
		t.Setenv(textNormalizationEnv, raw)
		if got := textNormalizationFromEnv(); got != want {
			t.Errorf("%s=%q: on = %v, want %v", textNormalizationEnv, raw, got, want)
		}
	}
}

func TestPDFAnalysisConfig(t *testing.T) {
	for _, on := range []bool{true, false} {
		cfg := pdfAnalysisConfig(on)
		if cfg.DisableTextNormalization == on {
			t.Errorf("normalization on=%v: DisableTextNormalization = %v", on, cfg.DisableTextNormalization)
		}
		if cfg.ScoreThreshold != core.DefaultScoreThreshold || !cfg.RemoveConflicts {
			t.Errorf("pdf config %+v, want the core default threshold and RemoveConflicts", cfg)
		}
	}
}

// TestCompatDepsFor: the compat surface gets the server's normalization
// setting and the core default threshold.
func TestCompatDepsFor(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	for _, on := range []bool{true, false} {
		d := compatDepsFor(engine, metrics.NewNoop(), "patterns", on)
		if d.DisableTextNormalization == on {
			t.Errorf("normalization on=%v: Deps.DisableTextNormalization = %v", on, d.DisableTextNormalization)
		}
		if d.DefaultScoreThreshold != core.DefaultScoreThreshold {
			t.Errorf("DefaultScoreThreshold = %v, want core.DefaultScoreThreshold", d.DefaultScoreThreshold)
		}
	}
}

func TestMountPresidioCompat_LogsTheMount(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	engine := anonde.DefaultAnalyzerEngine()
	svc := core.NewService(engine, anonde.DefaultAnonymizerEngine(),
		store.NewMemoryVault(), store.NewMemoryStore(), &policy.Static{}, metrics.NewNoop())
	mountPresidioCompat(api.NewHTTPServer(svc), compatDepsFor(engine, metrics.NewNoop(), "patterns", true))
	if n := strings.Count(buf.String(), "/presidio/"); n != 1 {
		t.Fatalf("boot log mentions /presidio/ %d times, want one line:\n%s", n, buf.String())
	}
}

// TestSupportedEntityTypes: the telemetry allow-set holds the built-in
// types, sorted and unique, and main reads it before the recognizer
// config file can add a type.
func TestSupportedEntityTypes(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	before := supportedEntityTypes(engine)
	for _, want := range []string{"EMAIL_ADDRESS", "PERSON", "UUID", "IBAN_CODE"} {
		if !slices.Contains(before, want) {
			t.Errorf("built-in types lack %s: %v", want, before)
		}
	}
	if !sort.StringsAreSorted(before) || len(slices.Compact(slices.Clone(before))) != len(before) {
		t.Fatalf("not sorted and unique: %v", before)
	}

	t.Setenv(config.RecognizersConfigEnv, writeConfig(t, bootConfig))
	applyRecognizersConfigFromEnv(engine)
	if slices.Contains(before, "EMPLOYEE_ID") {
		t.Fatal("the set read before the config holds a custom type")
	}
	if !slices.Contains(supportedEntityTypes(engine), "EMPLOYEE_ID") {
		t.Fatal("the config's type is not in the registry; the ordering check above proves nothing")
	}
}

// TestServer_UUIDDetectOnly composes the HTTP surface the way main() does
// and checks the UUID detect-only default end to end: a UUID is reported on the
// native API and on /presidio/analyze, and neither mints a vault token
// for it.
func TestServer_UUIDDetectOnly(t *testing.T) {
	const id = "c0ffee42-beef-4cab-8dad-0badcafe0bad"
	engine := anonde.DefaultAnalyzerEngine()
	vault := store.NewMemoryVault()
	svc := core.NewService(engine, anonde.DefaultAnonymizerEngine(),
		vault, store.NewMemoryStore(), &policy.Static{}, metrics.NewNoop())
	httpAPI := api.NewHTTPServer(svc)
	mountPresidioCompat(httpAPI, compatDepsFor(engine, metrics.NewNoop(), "patterns", true))
	ts := httptest.NewServer(newConcurrencyLimiter(0).wrap(httpAPI.Routes()))
	defer ts.Close()

	post := func(path string, body any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s: %s", path, resp.Status)
		}
		var out any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if list, ok := out.([]any); ok {
			return map[string]any{"results": list}
		}
		return out.(map[string]any)
	}

	text := "Request " + id + " failed for alice@example.com."
	created := post("/v1/anonymizations", map[string]any{"tenant_id": "demo", "content": text, "options": map[string]any{"language": "en"}})
	if got := created["anonymized_content"].(string); !strings.Contains(got, id) || strings.Contains(got, "alice@example.com") {
		t.Fatalf("anonymized_content = %q; want the UUID verbatim and the email tokenized", got)
	}
	sawUUID := false
	for _, f := range created["findings"].([]any) {
		sawUUID = sawUUID || f.(map[string]any)["entity_type"] == "UUID"
	}
	if !sawUUID {
		t.Fatalf("findings lack the UUID: %v", created["findings"])
	}
	for _, tok := range created["tokens"].([]any) {
		if tok.(map[string]any)["entity_type"] == "UUID" {
			t.Fatalf("a UUID token was minted: %v", created["tokens"])
		}
	}
	if n := vault.Stats().Entries; n != 1 {
		t.Fatalf("vault holds %d entries after create, want 1 (the email)", n)
	}

	analyzed := post("/presidio/analyze", map[string]any{"text": text, "language": "en"})
	sawUUID = false
	for _, r := range analyzed["results"].([]any) {
		sawUUID = sawUUID || r.(map[string]any)["entity_type"] == "UUID"
	}
	if !sawUUID {
		t.Fatalf("/presidio/analyze lacks the UUID: %v", analyzed["results"])
	}
	if n := vault.Stats().Entries; n != 1 {
		t.Fatalf("vault holds %d entries after /presidio/analyze, want still 1", n)
	}
}

// TestNewService_AppliesTextNormalization: the service main() builds
// follows ANONDE_TEXT_NORMALIZATION.
func TestNewService_AppliesTextNormalization(t *testing.T) {
	const email = "jane.doe\u200B@example.com"
	doc := "write to " + email + " today"
	for _, on := range []bool{true, false} {
		svc := newService(anonde.DefaultAnalyzerEngine(), store.NewMemoryVault(), store.NewMemoryStore(),
			metrics.NewNoop(), core.VersionInfo{APIVersion: "v1"}, on)
		resp, err := svc.Analyze(context.Background(), core.AnalyzeRequest{Content: doc, Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range resp.Findings {
			found = found || (f.EntityType == "EMAIL_ADDRESS" && doc[f.Start:f.End] == email)
		}
		if found != on {
			t.Fatalf("normalization on=%v: zero-width-split email found = %v; findings %+v", on, found, resp.Findings)
		}
	}
}

// TestGaugesConfig: anonde_config_recognizers reports the config file's
// recognizers; anonde_custom_recognizers keeps reporting the registry.
func TestGaugesConfig(t *testing.T) {
	engine := anonde.DefaultAnalyzerEngine()
	reg := prometheus.NewRegistry()
	metrics.RegisterGauges(reg, gaugesConfig(store.NewMemoryVault(), store.NewMemoryStore(), engine,
		map[string]bool{"EmployeeIDRecognizer": true, "WeakTicket": true}, "patterns"))
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			got[mf.GetName()] = m.GetGauge().GetValue()
		}
	}
	if got["anonde_config_recognizers"] != 2 {
		t.Fatalf("anonde_config_recognizers = %v, want 2", got["anonde_config_recognizers"])
	}
	if want := float64(len(engine.Registry.All())); got["anonde_custom_recognizers"] != want {
		t.Fatalf("anonde_custom_recognizers = %v, want the registry size %v", got["anonde_custom_recognizers"], want)
	}
}

// TestTeeTelemetry_HeartbeatOnlyNamesBuiltins: with the recorder main()
// builds, an entity type outside the built-in set reaches the heartbeat
// as CUSTOM, even from a recognizer that is not a config recognizer.
func TestTeeTelemetry_HeartbeatOnlyNamesBuiltins(t *testing.T) {
	collector := telemetry.NewCollector()
	rec := teeTelemetry(metrics.NewNoop(), collector, []string{"EMAIL_ADDRESS"}, nil)
	rec.EntityDetected("PROJECT_NORDLICHT", "SomeRecognizer", 0.9)
	rec.EntityDetected("EMAIL_ADDRESS", "EmailRecognizer", 1.0)

	bodies := make(chan []byte, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case bodies <- b:
		default:
		}
	}))
	defer ts.Close()
	stop := telemetry.Start(context.Background(), telemetry.Config{
		Enabled: true, Endpoint: ts.URL, Collector: collector,
		Static: telemetry.StaticInfo{InstallID: "test", Backend: "patterns"},
	})
	defer stop()
	var body []byte
	select {
	case body = <-bodies:
	case <-time.After(10 * time.Second):
		t.Fatal("no heartbeat sent")
	}
	if bytes.Contains(bytes.ToUpper(body), []byte("NORDLICHT")) {
		t.Fatalf("heartbeat carries a non-built-in type name: %s", body)
	}
	var hb struct {
		EntityCounts map[string]uint64 `json:"entity_counts"`
	}
	if err := json.Unmarshal(body, &hb); err != nil {
		t.Fatal(err)
	}
	if hb.EntityCounts["CUSTOM"] != 1 || hb.EntityCounts["EMAIL_ADDRESS"] != 1 || len(hb.EntityCounts) != 2 {
		t.Fatalf("entity_counts = %v, want CUSTOM:1 EMAIL_ADDRESS:1", hb.EntityCounts)
	}
}
