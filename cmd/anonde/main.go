package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
	"github.com/anonde-io/anonde/config"
	"github.com/anonde-io/anonde/internal/api"
	"github.com/anonde-io/anonde/internal/api/presidiocompat"
	"github.com/anonde-io/anonde/internal/content"
	"github.com/anonde-io/anonde/internal/core"
	"github.com/anonde-io/anonde/internal/metrics"
	"github.com/anonde-io/anonde/internal/policy"
	"github.com/anonde-io/anonde/internal/store"
	"github.com/anonde-io/anonde/internal/telemetry"
)

func main() {
	addr := listenAddr()
	analyzerEngine, backendName, modelName := analyzerFromEnv()

	// One-shot bootstrap used by Dockerfile.anonde-ner: initialise the
	// active analyzer, run one trivial inference call to force the NER
	// backend to download / cache its model into GLINER_MODELS_DIR, then
	// exit cleanly. The runtime image then ships with the model on disk
	// and never needs network access at startup.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DOWNLOAD_MODELS_ONLY")), "1") {
		downloadModelsAndExit(analyzerEngine)
	}

	// The entity types the built-in recognizers report, read before the
	// recognizer config file can add any: the telemetry heartbeat names
	// only these and counts every other type as CUSTOM.
	builtinEntityTypes := supportedEntityTypes(analyzerEngine)

	// Custom recognizers and disabled built-ins from the YAML file in
	// ANONDE_RECOGNIZERS_CONFIG. Applied to the engine's registry, so it
	// holds for every ANALYZER_BACKEND, and before anything serves.
	customRecognizers := applyRecognizersConfigFromEnv(analyzerEngine)

	// Zero-width / full-width text normalization, on unless
	// ANONDE_TEXT_NORMALIZATION turns it off. Applies to every surface
	// that analyzes text: the native API, /presidio/ and the PDF path.
	textNormalization := textNormalizationFromEnv()

	vaultTTL := durationFromEnv("ANONDE_VAULT_TTL", 0)
	storeTTL := durationFromEnv("ANONDE_STORE_TTL", 0)
	maxBytes := bytesFromEnv("MAX_CONTENT_BYTES", api.DefaultMaxRequestBytes)

	vault, anonStore, storeName, closeStore := selectStoreBackend(vaultTTL, storeTTL)
	defer closeStore()

	// Build the metrics surface once. The Recorder is wired into both
	// the analyzer and the core.Service, and the same private registry
	// backs the optional second listener below. Opt-out is total: with
	// METRICS_ENABLED=false the analyzer/Service see a no-op Recorder
	// and the second listener is suppressed regardless of METRICS_BIND.
	metricsEnabled := boolFromEnv("METRICS_ENABLED", true)
	var (
		metricsReg *prometheus.Registry
		recorder   metrics.Recorder
	)
	if metricsEnabled {
		metricsReg = prometheus.NewRegistry()
		recorder = metrics.New(metricsReg)
	} else {
		recorder = metrics.NewNoop()
	}
	// Telemetry wiring. Default-on, opt-out via ANONDE_TELEMETRY=off
	// or hard-off via ANONDE_OFFLINE=1. When enabled, the collector
	// is wrapped around the metrics Recorder so a single observation
	// in the Service path feeds both /metrics and the heartbeat
	// payload, with no duplication of measurement code. The static
	// half of the payload (install id, version, backend, build tag)
	// is resolved here so the Service layer never sees telemetry.
	telemetryCfg, telemetryCollector := buildTelemetryConfig(backendName)
	if telemetryCollector != nil {
		recorder = teeTelemetry(recorder, telemetryCollector, builtinEntityTypes, customRecognizers)
	}
	analyzerEngine.SetMetrics(recorder)

	svc := newService(analyzerEngine, vault, anonStore, recorder, core.VersionInfo{
		AnalyzerBackend: backendName,
		Model:           modelName,
		BuildSHA:        buildSHA(),
		GoVersion:       runtime.Version(),
		APIVersion:      "v1",
	}, textNormalization)

	// Register the scrape-time gauges collector now that vault / store
	// / analyzer are all known. Each callback is a thin adapter to keep
	// the metrics package free of internal/core and internal/store
	// dependencies (and vice versa). Wired only when metrics are on,
	// otherwise the registry doesn't exist.
	if metricsEnabled {
		metrics.RegisterGauges(metricsReg, gaugesConfig(vault, anonStore, analyzerEngine, customRecognizers, backendName))
	}

	httpAPI := api.NewHTTPServer(svc)
	httpAPI.SetMaxRequestBytes(maxBytes)
	mountPresidioCompat(httpAPI, compatDepsFor(analyzerEngine, recorder, backendName, textNormalization))

	// ANONDE_MAX_CONCURRENT_REQUESTS gates total in-flight HTTP work.
	// Unset / 0 / negative = unlimited (current behaviour). Recommended
	// values: patterns-only ~8×vCPU, NER ~1.5×GLINER_POOL_SIZE. A request
	// holds many times its body in memory, so the cap and MAX_CONTENT_BYTES
	// together must fit the host's RAM: see concurrencyPeakMiB and
	// docs/DEPLOYMENT.md "HTTP concurrency budget".
	concurrencyCap := concurrencyCapFromEnv()
	log.Print(concurrencyBudgetLine(maxBytes, concurrencyCap, storeIsBbolt(storeName)))

	// OpenAI-compatible proxy (POST /v1/chat/completions). Always
	// mounted; upstream defaults to OpenAI. The upstream provider is
	// chosen in-band by a "provider/model" prefix on the model field
	// (v0.1 supports "openai/" only). Point ANONDE_OPENAI_BASE_URL at
	// any OpenAI-compatible endpoint (e.g. a local Ollama) to retarget.
	openAIBase := strings.TrimSpace(os.Getenv("ANONDE_OPENAI_BASE_URL"))
	httpAPI.SetOpenAIProxy(api.OpenAIProxyConfig{
		UpstreamBaseURL:  openAIBase,
		UpstreamAPIKey:   strings.TrimSpace(os.Getenv("ANONDE_OPENAI_API_KEY")),
		DefaultTenant:    strings.TrimSpace(os.Getenv("ANONDE_PROXY_TENANT")),
		RequestTimeout:   durationFromEnv("ANONDE_PROXY_TIMEOUT", 0),
		MaxResponseBytes: bytesFromEnv("ANONDE_PROXY_MAX_RESPONSE_BYTES", 0),
	})
	if openAIBase == "" {
		openAIBase = "https://api.openai.com/v1 (default)"
	}
	log.Printf("openai-compatible proxy enabled at POST /v1/chat/completions (upstream=%s)", openAIBase)

	// PDF redaction endpoint (POST /v1/anonymizations/pdf). Opt-in
	// via ANONDE_PDF_ENABLED=1 because it requires pdftoppm + tesseract
	// on PATH for OCR on scanned PDFs and loads a ~500 MB YOLOS
	// signature-detection model into memory. Endpoint returns 501 with
	// a pointer at this env var when disabled.
	//
	// The YOLOS signature detector is always loaded when PDF is enabled
	// there's no per-request way to skip it, and the
	// ANONDE_PDF_VISION_MODEL split flag has been retired. Memory cost
	// (~500 MB resident) is the price of accepting PDFs; operators who
	// can't afford it should leave ANONDE_PDF_ENABLED unset and route
	// PDF traffic to a separate node.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("ANONDE_PDF_ENABLED")), "1") {
		opts := content.RedactPDFOptions{
			Engine:          analyzerEngine,
			AnalysisCfg:     pdfAnalysisConfig(textNormalization),
			DPI:             200,
			BoxPadding:      2,
			VisualHeuristic: true,
		}
		detector, derr := content.LoadSignatureDetector(strings.TrimSpace(os.Getenv("ANONDE_SIGNATURE_MODEL_PATH")))
		if derr != nil {
			log.Fatalf("ANONDE_PDF_ENABLED=1 but failed to load signature detector: %v", derr)
		}
		opts.VisualDetector = detector
		svc.SetPDFRedactor(core.NewPDFRedactor(opts))
		log.Printf("pdf endpoint enabled at POST /v1/anonymizations/pdf + GET /v1/anonymizations/{id}/reveal-pdf (signature detector loaded)")
	}

	// Wrap the routes in the concurrency limiter as the outermost layer
	// so health checks ARE gated too; that's intentional. An unhealthy
	// server should signal "busy" so load balancers route elsewhere.
	handler := newConcurrencyLimiter(concurrencyCap).wrap(httpAPI.Routes())

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		Protocols:         api.NewServerProtocols(),
	}

	// Optional second listener for /metrics + /healthz. We keep
	// Prometheus off the public :8081 surface so an operator can
	// expose 8081 publicly while leaving the metrics endpoint bound
	// to localhost (recommended: METRICS_BIND=127.0.0.1:9090) or to a
	// private network interface. METRICS_BIND empty → no second
	// listener, no surface change vs. pre-metrics anonde.
	metricsBind := strings.TrimSpace(os.Getenv("METRICS_BIND"))
	if metricsEnabled && metricsBind != "" {
		startMetricsListener(metricsBind, metricsReg)
	}

	// Start the telemetry sender after the HTTP listener is built but
	// before it blocks on ListenAndServe. The returned stop func is
	// kept for a future graceful-shutdown handler; today it just
	// runs on the fatal-error return path, which is correct enough
	// — the kernel kills the goroutine on a hard exit and the next
	// boot's last_heartbeat check makes that safe.
	stopTelemetry := telemetry.Start(context.Background(), telemetryCfg)
	defer stopTelemetry()

	// Bind the listener before the model-load gates so the port is open
	// while they run, with /healthz reporting 503 until they pass. An
	// unbound port reads as an unreachable machine to a proxy front-end,
	// which surfaces to callers as an opaque error, not "still booting".
	httpAPI.SetReady(false)

	go func() {
		// Still fail-closed: a verification failure exits non-zero, it
		// just does so with the port bound.
		verifyNERBackendOrFail(analyzerEngine, backendName)

		// Forces the sync.Once-gated ONNX session creation now so the
		// first real request sees ~150 ms instead of 5-30 s. Keep
		// ANONDE_WARMUP_TIMEOUT above the observed load time.
		if strings.EqualFold(strings.TrimSpace(os.Getenv("WARMUP_ON_START")), "1") {
			warmupAnalyzer(analyzerEngine)
		}

		httpAPI.SetReady(true)
		log.Printf("anonde server ready: analyzer gates passed, /healthz now 200")
	}()

	log.Printf("anonde server listening on %s (max_request_bytes=%d backend=%s model=%s store=%s)",
		addr, maxBytes, backendName, modelName, storeName)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// applyRecognizersConfigFromEnv applies the recognizer config file named
// by ANONDE_RECOGNIZERS_CONFIG to engine's registry and returns the names
// of the custom recognizers it added. Unset or empty is a no-op. Any
// problem (unreadable file, unknown key, invalid regex, out-of-range
// score, unknown or NER name under disable, a name clash) exits the
// process with every problem listed by file:line: a config the server
// cannot honour must never boot as if it applied.
func applyRecognizersConfigFromEnv(engine *analyzer.AnalyzerEngine) map[string]bool {
	path := strings.TrimSpace(os.Getenv(config.RecognizersConfigEnv))
	if path == "" {
		return nil
	}
	custom, lines, err := applyRecognizersConfig(engine, path)
	if err != nil {
		log.Fatalf("%s: %v", config.RecognizersConfigEnv, err)
	}
	for _, l := range lines {
		log.Print(l)
	}
	return custom
}

// applyRecognizersConfig loads the file at path, applies it to engine's
// registry and returns the custom recognizer names plus the boot log
// lines: what changed, then warnings for custom scores the default
// request threshold drops. Never logs regexes or deny-list terms, which
// may themselves be PII.
func applyRecognizersConfig(engine *analyzer.AnalyzerEngine, path string) (map[string]bool, []string, error) {
	cfg, err := config.LoadRecognizers(path)
	if err != nil {
		return nil, nil, err
	}
	if err := cfg.Apply(engine.Registry); err != nil {
		return nil, nil, err
	}
	custom := map[string]bool{}
	var added []string
	for _, r := range cfg.Recognizers() {
		custom[r.Name()] = true
		added = append(added, r.Name())
	}
	lines := []string{fmt.Sprintf("recognizers config %s: added %d custom recognizer(s) %s, disabled %d built-in(s) %s",
		path, len(added), quotedList(added), len(cfg.Disabled()), quotedList(cfg.Disabled()))}
	for _, w := range cfg.Warnings(core.DefaultScoreThreshold) {
		lines = append(lines, fmt.Sprintf("recognizers config: WARNING: %s:%s", path, w))
	}
	return custom, lines, nil
}

// quotedList renders names as ["a", "b c"], unambiguous when a name
// contains spaces.
func quotedList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// newService builds the core service the transports share, with the
// server's version info and text normalization setting.
func newService(engine *analyzer.AnalyzerEngine, vault core.Vault, anonStore core.Store, recorder metrics.Recorder, version core.VersionInfo, textNormalization bool) *core.Service {
	svc := core.NewService(engine, anonde.DefaultAnonymizerEngine(), vault, anonStore, &policy.Static{}, recorder)
	svc.SetVersionInfo(version)
	svc.SetTextNormalization(textNormalization)
	return svc
}

// gaugesConfig adapts the vault, store and registry to the scrape-time
// gauges, keeping the metrics package free of internal/core and
// internal/store dependencies (and vice versa). custom is the set of
// recognizers the recognizer config file added.
func gaugesConfig(vault core.Vault, anonStore core.Store, engine *analyzer.AnalyzerEngine, custom map[string]bool, backend string) metrics.GaugesConfig {
	return metrics.GaugesConfig{
		Vault: func() metrics.Stats {
			s := vault.Stats()
			return metrics.Stats{Entries: s.Entries, Bytes: s.Bytes}
		},
		Store: func() metrics.Stats {
			s := anonStore.Stats()
			return metrics.Stats{Entries: s.Entries, Bytes: s.Bytes}
		},
		CustomRecognizers: func() int { return len(engine.Registry.All()) },
		ConfigRecognizers: func() int { return len(custom) },
		NEREnabled:        func() bool { return backend != "patterns" && backend != "" },
		Build: metrics.BuildInfo{
			Version:   buildSHA(),
			BuildTags: buildTagsLabel(),
			Backend:   backend,
		},
	}
}

// teeTelemetry limits the heartbeat to builtins, the entity types of the
// built-in recognizers (any other name is counted as CUSTOM), and tees
// recorder observations into the collector through wrapTelemetry.
func teeTelemetry(local metrics.Recorder, c *telemetry.Collector, builtins []string, custom map[string]bool) metrics.Recorder {
	c.KnownEntityTypes(builtins)
	return wrapTelemetry(local, c, custom)
}

// wrapTelemetry tees recorder observations into the telemetry collector.
// Findings from the custom recognizers of the recognizer config file are
// counted under metrics.CustomEntityType ("CUSTOM") in the heartbeat: the
// operator's own type names (EMPLOYEE_ID, ACME_PROJECT_...) never leave
// the host. The local recorder (Prometheus /metrics, or no-op) still sees
// the real type and recognizer names. Without custom recognizers this is
// exactly telemetry.WrapRecorder.
func wrapTelemetry(local metrics.Recorder, c *telemetry.Collector, custom map[string]bool) metrics.Recorder {
	return telemetry.WrapRecorderCustom(local, c, custom)
}

// supportedEntityTypes lists, sorted and once each, every entity type a
// recognizer in engine's registry declares.
func supportedEntityTypes(engine *analyzer.AnalyzerEngine) []string {
	set := map[string]bool{}
	for _, r := range engine.Registry.All() {
		for _, e := range r.SupportedEntities() {
			if e != "" {
				set[e] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// textNormalizationEnv turns the analyzer's zero-width / full-width text
// normalization off server-wide when set to off, 0 or false.
const textNormalizationEnv = "ANONDE_TEXT_NORMALIZATION"

// textNormalizationFromEnv reports whether text normalization is on: yes
// unless textNormalizationEnv says off (off|0|false|no). An unrecognised
// value is logged and keeps it on, the safe side for a redaction tool.
// Turning it off is logged, since it lets obfuscated identifiers through.
func textNormalizationFromEnv() bool {
	on := boolFromEnv(textNormalizationEnv, true)
	if !on {
		log.Printf("text normalization DISABLED (%s=%s): identifiers split by zero-width characters "+
			"or typed in full-width form are not detected", textNormalizationEnv, strings.TrimSpace(os.Getenv(textNormalizationEnv)))
	}
	return on
}

// pdfAnalysisConfig is the boot-time analyzer config of the PDF endpoint:
// the server's default threshold and normalization setting, conflicts
// resolved. Per-request PDF options are merged on top (core.RedactOptions).
func pdfAnalysisConfig(textNormalization bool) analyzer.AnalysisConfig {
	return analyzer.AnalysisConfig{
		ScoreThreshold:           core.DefaultScoreThreshold,
		RemoveConflicts:          true,
		DisableTextNormalization: !textNormalization,
	}
}

// compatDepsFor is presidioCompatDeps plus the server's text
// normalization setting, so ANONDE_TEXT_NORMALIZATION covers /presidio/
// as it covers the native API.
func compatDepsFor(engine *analyzer.AnalyzerEngine, recorder metrics.Recorder, backend string, textNormalization bool) presidiocompat.Deps {
	d := presidioCompatDeps(engine, recorder, backend)
	d.DisableTextNormalization = !textNormalization
	return d
}

// mountPresidioCompat serves the Presidio-compatible surface at
// /presidio/ and says so in the boot log, next to the other mounts.
func mountPresidioCompat(httpAPI *api.HTTPServer, d presidiocompat.Deps) {
	httpAPI.SetPresidioCompat(d)
	log.Printf("presidio-compatible REST enabled at /presidio/ (stateless: no vault or store writes, no tokens)")
}

// presidioCompatDeps wires the Presidio-compatible surface (/presidio/)
// to the engine this server booted, so compat requests see the same
// recognizers and NER backend as the native API, and record on the same
// metrics Recorder. The surface is stateless: it gets the analyzer,
// never the vault or the store.
func presidioCompatDeps(engine *analyzer.AnalyzerEngine, recorder metrics.Recorder, backend string) presidiocompat.Deps {
	return presidiocompat.Deps{
		Analyzer: engine,
		// A closure, not engine.Registry.All, so a registry swapped in
		// after this call is still the one read at request time.
		Recognizers:           func() []analyzer.EntityRecognizer { return engine.Registry.All() },
		DefaultScoreThreshold: core.DefaultScoreThreshold,
		// Run NER when the backend has it, like the native API's
		// disable_ner default.
		DisableNER:      false,
		Logger:          slog.Default(),
		Metrics:         recorder,
		AnalyzerBackend: backend,
	}
}

// buildTelemetryConfig resolves the telemetry env-var surface and
// returns the Config + Collector pair main needs. Returns a nil
// collector and a disabled config when telemetry is off
// (ANONDE_TELEMETRY=off or ANONDE_OFFLINE=1) so callers can do a
// single `if collector != nil` check.
//
// Env precedence: ANONDE_OFFLINE=1 wins outright (the umbrella
// "no outbound calls" knob; covers telemetry and any future remote
// model fetches). Otherwise ANONDE_TELEMETRY=off / 0 / false / no
// disables; anything else keeps the default-on behaviour the launch
// plan calls for.
//
// The startup log line is emitted here so it lands near the
// "anonde server listening" line, where operators look first.
func buildTelemetryConfig(backendName string) (telemetry.Config, *telemetry.Collector) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("ANONDE_OFFLINE")), "1") {
		log.Printf("telemetry disabled (ANONDE_OFFLINE=1; all outbound calls suppressed)")
		return telemetry.Config{Enabled: false}, nil
	}
	if !boolFromEnv("ANONDE_TELEMETRY", true) {
		log.Printf("telemetry disabled (ANONDE_TELEMETRY=off)")
		return telemetry.Config{Enabled: false}, nil
	}

	id, dir, err := telemetry.LoadOrCreateInstallID()
	if err != nil {
		log.Printf("telemetry: install id unavailable (%v); disabling sender", err)
		return telemetry.Config{Enabled: false}, nil
	}
	if dir == "" {
		log.Printf("telemetry: install id is ephemeral; data dir not writable, heartbeat will run without cross-restart correlation")
	}

	endpoint := strings.TrimSpace(os.Getenv("ANONDE_TELEMETRY_URL"))
	if endpoint == "" {
		endpoint = telemetry.DefaultEndpoint
	}

	collector := telemetry.NewCollector()
	cfg := telemetry.Config{
		Enabled:   true,
		Endpoint:  endpoint,
		Collector: collector,
		DataDir:   dir,
		Static: telemetry.StaticInfo{
			InstallID: id,
			Version:   buildSHA(),
			BuildTag:  buildTagsLabel(),
			Backend:   backendName,
		},
	}
	// The disclosure line is verbatim from the launch plan; do not
	// soften it. Operators who care about telemetry read for the
	// opt-out instruction here.
	log.Printf("telemetry enabled (anonymous, 24h heartbeat). set ANONDE_TELEMETRY=off to disable.")
	return cfg, collector
}

// startMetricsListener spawns the second HTTP server in a goroutine.
// Only /metrics and /healthz are mounted; the public Connect / REST
// / gRPC routes stay on the primary listener. A non-fatal error on
// boot is logged but does not kill the main process: metrics being
// unavailable should not take the data plane down.
//
// Operators should bind to 127.0.0.1:9090 by default and let their
// network policy (or Prometheus scrape config) reach in over the
// loopback. Binding to :9090 exposes metrics on every interface and
// is acceptable only on an already-firewalled host.
func startMetricsListener(bind string, reg *prometheus.Registry) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		// Default registry is intentionally NOT used. EnableOpenMetrics
		// gives us exemplars-capable exposition (Prometheus 2.43+
		// accepts it transparently).
		EnableOpenMetrics: true,
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	srv := &http.Server{
		Addr:              bind,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("metrics listener on %s (routes: /metrics, /healthz)", bind)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("metrics listener stopped: %v", err)
		}
	}()
}

// buildTagsLabel reports which optional build tag set the binary was
// compiled with. Stamped onto anonde_build_info so dashboards can
// distinguish a patterns-only image (default build) from an NER
// image (-tags ner). Set by build_tags_*.go.
var buildTagsLabel = func() string { return "default" }

// boolFromEnv parses a yes/no/true/false/1/0-style env var with a
// fallback. Unrecognised values are logged-and-fall-back rather than
// fatal so a typo in a deploy doesn't gate startup.
func boolFromEnv(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch raw {
	case "":
		return fallback
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		log.Printf("ignoring %s=%q (use true|false); defaulting to %v", key, raw, fallback)
		return fallback
	}
}

// buildSHA pulls the vcs.revision stamp the Go toolchain bakes into
// the binary at build time. Returns "" when the build was made outside
// a git checkout (e.g. go run from a tarball).
func buildSHA() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}

// verifyNERBackendOrFail is the boot-time fail-closed guard for the
// silent-fallback bug class: when an NER backend was explicitly selected
// (ANALYZER_BACKEND=gliner|gliner-flat) but the model
// can't load, we exit non-zero rather than serve patterns-only while reporting
// backend=gliner and leaking PERSON/ORG/LOCATION with no error surfaced. No-op
// for the patterns backend, so that path and per-request disable_ner are
// unaffected. ANONDE_ALLOW_NER_FALLBACK=1 is a deliberate escape hatch that
// downgrades the hard exit to a loud ERROR log and boots patterns-only; OFF by
// default because fail-closed is the safe default for a redaction tool.
func verifyNERBackendOrFail(engine *analyzer.AnalyzerEngine, backendName string) {
	if backendName == "" || backendName == "patterns" {
		return
	}
	if !analyzer.HasNERRecognizer(engine) {
		// Usual cause: a default-build binary (no -tags ner) running with
		// ANALYZER_BACKEND=gliner.
		msg := fmt.Sprintf("ANALYZER_BACKEND=%s requested but no NER recognizer is registered "+
			"(is this binary built with -tags ner?); refusing to serve patterns-only under a NER backend label", backendName)
		if boolFromEnv("ANONDE_ALLOW_NER_FALLBACK", false) {
			log.Printf("ERROR: %s; ANONDE_ALLOW_NER_FALLBACK=1 set, degrading to patterns-only", msg)
			return
		}
		log.Fatalf("%s (set ANONDE_ALLOW_NER_FALLBACK=1 to deliberately degrade to patterns-only)", msg)
	}

	timeout := durationFromEnv("ANONDE_NER_VERIFY_TIMEOUT", 5*time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	log.Printf("verifying NER backend %q loads (timeout=%s) ...", backendName, timeout)
	start := time.Now()
	if err := analyzer.VerifyNERBackend(ctx, engine); err != nil {
		if boolFromEnv("ANONDE_ALLOW_NER_FALLBACK", false) {
			log.Printf("ERROR: NER backend %q failed to load after %s: %v; "+
				"ANONDE_ALLOW_NER_FALLBACK=1 set, degrading to patterns-only (PII recall reduced, leaks possible)",
				backendName, time.Since(start), err)
			return
		}
		log.Fatalf("NER backend %q failed to load after %s: %v "+
			"(refusing to start and silently fall back to patterns-only; "+
			"set ANONDE_ALLOW_NER_FALLBACK=1 to deliberately degrade instead)",
			backendName, time.Since(start), err)
	}
	log.Printf("NER backend %q verified in %s", backendName, time.Since(start))
}

// warmupAnalyzer forces the analyzer engine's lazy initialisation paths
// (notably the GLiNER ONNX session under sync.Once) to run before the HTTP
// server starts listening. On failure the process exits with the analyzer
// error, surfacing under-provisioning (OOM) at boot rather than as a hung
// first user request.
//
// The 5 minute timeout accommodates the worst-case cold disk read +
// pure-Go ONNX session init on the smallest VM. Tighten via
// ANONDE_WARMUP_TIMEOUT if you have a tighter SLA for boot latency.
func warmupAnalyzer(engine *analyzer.AnalyzerEngine) {
	timeout := durationFromEnv("ANONDE_WARMUP_TIMEOUT", 5*time.Minute)
	log.Printf("WARMUP_ON_START=1: priming analyzer (timeout=%s)", timeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	_, err := engine.Analyze(ctx, "John Smith works at Mercy Hospital.", analyzer.AnalysisConfig{
		Language:       "en",
		ScoreThreshold: 0.3,
	})
	if err != nil {
		log.Fatalf("analyzer warmup failed after %s: %v", time.Since(start), err)
	}
	// Analyze harvests partial results when the deadline fires instead of
	// erroring, so a nil err does not prove the model is primed.
	if ctx.Err() != nil {
		log.Printf("WARNING: analyzer warmup TIMED OUT after %s (%v): model is NOT primed; "+
			"raise ANONDE_WARMUP_TIMEOUT above the observed load time or scale the machine",
			time.Since(start), ctx.Err())
	} else {
		log.Printf("analyzer warmup complete in %s", time.Since(start))
	}

	// Pool pre-warm: the single Analyze above only initialised the first
	// pool instance. Walk the registry and call Warmup on every pool so
	// every instance pays the model-load cost concurrently NOW instead
	// of staggered across the first N user requests. The single Analyze
	// runs FIRST so any model-file download (DOWNLOAD_MODELS_ONLY-style
	// cold cache) happens once before the N parallel calls hammer the
	// same model file on disk.
	for _, rec := range engine.Registry.All() {
		switch p := rec.(type) {
		case *recognizers.GLiNERPool:
			log.Printf("warmup: pre-warming %T (size=%d) ...", p, p.Size())
			poolStart := time.Now()
			if err := p.Warmup(ctx); err != nil {
				log.Printf("warmup: %T failed after %s: %v (server continues; instances retry on first request)",
					p, time.Since(poolStart), err)
			} else {
				log.Printf("warmup: %T ready in %s", p, time.Since(poolStart))
			}
		case *recognizers.GLiNERFlatPool:
			log.Printf("warmup: pre-warming %T (size=%d) ...", p, p.Size())
			poolStart := time.Now()
			if err := p.Warmup(ctx); err != nil {
				log.Printf("warmup: %T failed after %s: %v (server continues; instances retry on first request)",
					p, time.Since(poolStart), err)
			} else {
				log.Printf("warmup: %T ready in %s", p, time.Since(poolStart))
			}
		}
	}
}

// concurrencyLimiter is a tiny semaphore-style HTTP middleware. Acquire
// is non-blocking; when the semaphore is full the (N+1)th request is
// rejected with 429 immediately instead of queueing. Queueing would
// just convert a throughput problem into a latency problem; backpressure
// to the caller is the correct shape for a self-hosted server with no
// idea what the operator's downstream SLO is.
//
// `cap <= 0` is the unlimited mode; wrap() returns the handler
// unchanged so there's zero overhead on the default-unset path.
type concurrencyLimiter struct {
	sem chan struct{}
}

// newConcurrencyLimiter builds a limiter from the configured cap. A cap
// of 0 or less returns a zero-value limiter (sem is nil) and wrap()
// becomes a no-op pass-through.
func newConcurrencyLimiter(cap int) *concurrencyLimiter {
	if cap <= 0 {
		return &concurrencyLimiter{}
	}
	return &concurrencyLimiter{sem: make(chan struct{}, cap)}
}

// wrap returns an http.Handler that gates `next` behind the semaphore
// when one is configured. The unlimited case skips the middleware
// entirely; identical to the pre-change behaviour.
//
// Panic discipline: the semaphore is correctly released even if the
// downstream handler panics (Go runs deferred funcs during unwind),
// but a bare panic would otherwise propagate up through net/http and
// drop the connection without a body. We recover here so the process
// stays alive AND the client sees a 500; wrapped in a nested
// defer-recover because writing to a response writer whose headers
// are already committed is itself an error path we don't want to
// re-panic from.
func (l *concurrencyLimiter) wrap(next http.Handler) http.Handler {
	if l == nil || l.sem == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case l.sem <- struct{}{}:
			defer func() { <-l.sem }()
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("panic in handler %s %s: %v", r.Method, r.URL.Path, rec)
					// Best-effort 500. If the writer is already
					// committed (headers + body sent) WriteHeader
					// silently no-ops; if Write itself panics
					// because the connection is gone, the nested
					// recover swallows it so we still exit cleanly.
					func() {
						defer func() { _ = recover() }()
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusInternalServerError)
						_, _ = w.Write([]byte(`{"error":"internal server error"}`))
					}()
				}
			}()
			next.ServeHTTP(w, r)
		default:
			// Semaphore full. Reject immediately with Retry-After.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"max concurrent requests reached, retry"}`))
		}
	})
}

// storeIsBbolt reports whether label, as selectStoreBackend returns it
// ("bbolt:<path> (…)"), names the bbolt store.
func storeIsBbolt(label string) bool {
	return strings.HasPrefix(label, "bbolt:")
}

// concurrencyBudgetLine is the boot log line on the HTTP layer's memory
// budget for the body cap maxBytes (0: none), the concurrency cap (< 1:
// none) and whether the store is bbolt. Without a body cap nothing bounds
// one request, so no figure is given.
func concurrencyBudgetLine(maxBytes int64, cap int, bbolt bool) string {
	const see = `; see docs/DEPLOYMENT.md "HTTP concurrency budget"`
	if maxBytes <= 0 {
		return "concurrency budget: NO BODY CAP (MAX_CONTENT_BYTES=0): a single request can use memory " +
			"without bound; set MAX_CONTENT_BYTES on any internet-facing or memory-constrained deployment" + see
	}
	store, scale := "", func(mib int64) int64 { return mib }
	if bbolt {
		store = ", ×1.5 for the bbolt store"
		scale = func(mib int64) int64 { return mib * 3 / 2 }
	}
	body := bodyMiB(maxBytes)
	if cap > 0 {
		return fmt.Sprintf("concurrency budget: max %d in-flight requests; worst-case in-flight memory "+
			"≈ %d MiB at a %d MiB body cap (64 MiB + body MiB × (40 + 20 × (cap − 1))%s, "+
			"before any NER model)"+see,
			cap, scale(concurrencyPeakMiB(maxBytes, cap)), body, store)
	}
	return fmt.Sprintf("concurrency budget: UNLIMITED (ANONDE_MAX_CONCURRENT_REQUESTS not a positive number): "+
		"set a cap on any internet-facing or memory-constrained deployment "+
		"(patterns-only ~8×vCPU, NER ~1.5×GLINER_POOL_SIZE); at a %d MiB body cap one request can take "+
		"about %d MiB and each further concurrent one about %d MiB more%s, before any NER model"+see,
		body, scale(concurrencyPeakMiB(maxBytes, 1)), scale(20*body), store)
}

// concurrencyPeakMiB is the worst-case in-flight memory of the HTTP layer,
// in MiB, for cap concurrent requests whose bodies reach maxBytes:
// 64 MiB + body MiB × (40 + 20 × (cap − 1)). The formula was measured on the
// 0.2.0 images with PII-dense input (deploy/helm/anonde/README.md "Sizing");
// the bbolt store adds about half again, and NER model instances come on top.
func concurrencyPeakMiB(maxBytes int64, cap int) int64 {
	if cap < 1 {
		cap = 1
	}
	return 64 + bodyMiB(maxBytes)*(40+20*int64(cap-1))
}

// bodyMiB is maxBytes in MiB, rounded up.
func bodyMiB(maxBytes int64) int64 {
	const mib = 1 << 20
	return (maxBytes + mib - 1) / mib
}

// concurrencyCapFromEnv parses ANONDE_MAX_CONCURRENT_REQUESTS. Unset /
// 0 / negative returns 0 ("unlimited", current behaviour); malformed
// values are logged and treated as unset. Matches the GLINER_POOL_SIZE
// precedent; a typo never blocks boot.
func concurrencyCapFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("ANONDE_MAX_CONCURRENT_REQUESTS"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		log.Printf("ANONDE_MAX_CONCURRENT_REQUESTS=%q ignored: %v (no concurrency cap)", raw, err)
		return 0
	}
	if n < 1 {
		return 0
	}
	return n
}

// downloadModelsAndExit triggers a single inference call so the configured
// backend's underlying NER model is fetched into its cache directory, then
// exits. Used at Docker build time (see Dockerfile.anonde-ner) to bake
// the model into the runtime image; the runtime then has no cold-start
// download and needs no outbound network access.
//
// Timeout is generous (10 minutes) because the first call also has to
// download the model files from HuggingFace Hub on slow links.
func downloadModelsAndExit(engine *analyzer.AnalyzerEngine) {
	log.Println("DOWNLOAD_MODELS_ONLY=1: warming up backend so model artifacts are cached, then exiting")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	_, err := engine.Analyze(ctx, "John Smith works at Mercy Hospital.", analyzer.AnalysisConfig{
		Language:       "en",
		ScoreThreshold: 0.3,
	})
	if err != nil {
		log.Fatalf("model warmup failed: %v", err)
	}
	log.Println("models cached successfully")
	os.Exit(0)
}

func listenAddr() string {
	if addr := strings.TrimSpace(os.ExpandEnv(os.Getenv("ANONDE_ADDR"))); addr != "" {
		return addr
	}
	if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
		return ":" + port
	}
	return ":8080"
}

// analyzerFromEnv selects the NER backend.
//
// Default: patterns (no NER, no model download, no external service).
// This is the fast / safe default and what Dockerfile.anonde ships. The
// German recognizer kernel covers most clinical PII without NER.
//
// Opt-ins:
//
//   - ANALYZER_BACKEND=gliner; in-process GLiNER PII via yalue/onnxruntime_go.
//     Open-set NER with strong German clinical recall
//     (see bench/corpora/openmed/REPORT_FINAL.md). Requires `-tags ner` AND
//     CGO_ENABLED=1 AND libonnxruntime.so reachable at runtime.
//   - ANALYZER_BACKEND=gliner-flat; single GLiNER recognizer with the
//     flat / token decoder (knowledgator/gliner-pii-large-v1.0 and other
//     4-input BIO ONNX exports). Same build / CGO / libonnxruntime
//     requirements as gliner (`-tags ner`). Same env knobs (GLINER_MODEL,
//     GLINER_THRESHOLD, GLINER_MODELS_DIR, ORT_SO_PATH).
//
// Presidio is no longer a runtime backend. To benchmark anonde against
// Presidio, see bench/corpora/ai4privacy_en/.
//
// Pool sizing (gliner / gliner-flat):
//
//   - GLINER_POOL_SIZE; integer ≥ 2 builds an N-instance pool for the
//     GLiNER recognizer (span decoder for `gliner`, flat decoder for
//     `gliner-flat`). Unset / 0 / 1 → single recognizer
//     (current behaviour, no change).
//
// Memory cost is the binding constraint: about 900 MiB per instance of
// the FP32 BASE model the NER image ships (measured on 0.2.0; see
// docs/DEPLOYMENT.md and the Helm chart's values.yaml). Size pools
// against your VM's RAM, not your CPU count.
//
// ONNX Runtime session tuning (all GLiNER backends):
//
//   - ANONDE_ORT_INTRA_OP_THREADS; integer ≥ 1. Number of threads
//     ORT uses INSIDE one op (e.g. a matmul). Unset → ORT default
//     (num cores). Lower this when stacking pools; e.g. a 4-instance
//     pool with intra=4 contends for all CPUs; intra=2 may improve
//     total throughput by reducing thread-pool oversubscription.
//   - ANONDE_ORT_INTER_OP_THREADS; integer ≥ 1. Number of threads ORT
//     uses to run independent ops in parallel. Unset → ORT default
//     (1). Rarely worth raising on transformer graphs.
//   - ANONDE_ORT_GRAPH_OPT_LEVEL; "disabled" | "basic" | "extended"
//     | "all". Unset → ORT default ("basic"). "all" can shave a few
//     percent off latency at the cost of longer session-open time
//     (which the warmup absorbs).
func analyzerFromEnv() (*analyzer.AnalyzerEngine, string, string) {
	backend := strings.ToLower(strings.TrimSpace(getenvDefault("ANALYZER_BACKEND", "patterns")))
	switch backend {
	case "patterns", "patterns-only", "":
		log.Printf("analyzer backend: patterns-only (no NER)")
		return anonde.DefaultAnalyzerEngine(), "patterns", ""
	case "gliner":
		modelName := getenvDefault("GLINER_MODEL", "onnx-community/gliner_multi_pii-v1")
		onnxPath := glinerOnnxFileFromEnv(modelName)
		threshold := glinerThresholdFromEnv()
		labels, labelToEntity := glinerLabelSetFromEnv()
		cfg := recognizers.GLiNERConfig{
			ModelsDir:         os.Getenv("GLINER_MODELS_DIR"),
			ModelName:         modelName,
			OnnxFilePath:      onnxPath,
			AutoDownload:      true,
			SharedLibraryPath: os.Getenv("ORT_SO_PATH"),
			Threshold:         threshold,
			ClassThresholds:   glinerClassThresholdsFromEnv(),
			SpanFilter:        glinerSpanFilterFromEnv(),
			// nil → library chat default; GLINER_LABEL_SET pins clinical/finance/legal.
			Labels:        labels,
			LabelToEntity: labelToEntity,
		}
		if poolSize := glinerPoolSizeFromEnv("GLINER_POOL_SIZE"); poolSize >= 2 {
			pool, err := recognizers.NewGLiNERPool(cfg, poolSize)
			if err != nil {
				log.Fatalf("gliner pool init (size=%d): %v", poolSize, err)
			}
			log.Printf("analyzer backend: gliner pool (size=%d, model=%s, onnx=%s, threshold=%.2f)", poolSize, modelName, onnxPath, threshold)
			return anonde.DefaultAnalyzerEngineWithGLiNERPool(pool), "gliner", modelName
		}
		log.Printf("analyzer backend: gliner (model=%s, onnx=%s, threshold=%.2f)", modelName, onnxPath, threshold)
		return anonde.DefaultAnalyzerEngineWithGLiNERConfig(cfg), "gliner", modelName
	case "gliner-flat":
		// Single flat / token-decoder GLiNER (4-input BIO ONNX export).
		// Same knobs as `gliner`; GLINER_MODEL, GLINER_THRESHOLD,
		// GLINER_MODELS_DIR, ORT_SO_PATH. Defaults aimed at the LARGE PII
		// model since that's the canonical flat-decoder export today.
		modelName := getenvDefault("GLINER_MODEL", "knowledgator/gliner-pii-large-v1.0")
		onnxPath := glinerOnnxFileFromEnv(modelName)
		threshold := glinerThresholdFromEnv()
		labels, labelToEntity := glinerLabelSetFromEnv()
		cfg := recognizers.GLiNERConfig{
			ModelsDir:         os.Getenv("GLINER_MODELS_DIR"),
			ModelName:         modelName,
			OnnxFilePath:      onnxPath,
			AutoDownload:      true,
			SharedLibraryPath: os.Getenv("ORT_SO_PATH"),
			Threshold:         threshold,
			ClassThresholds:   glinerClassThresholdsFromEnv(),
			SpanFilter:        glinerSpanFilterFromEnv(),
			// nil → library chat default; GLINER_LABEL_SET pins clinical/finance/legal.
			Labels:        labels,
			LabelToEntity: labelToEntity,
		}
		if poolSize := glinerPoolSizeFromEnv("GLINER_POOL_SIZE"); poolSize >= 2 {
			pool, err := recognizers.NewGLiNERFlatPool(cfg, poolSize)
			if err != nil {
				log.Fatalf("gliner-flat pool init (size=%d): %v", poolSize, err)
			}
			log.Printf("analyzer backend: gliner-flat pool (size=%d, model=%s, onnx=%s, threshold=%.2f)", poolSize, modelName, onnxPath, threshold)
			return anonde.DefaultAnalyzerEngineWithGLiNERFlatPool(pool), "gliner-flat", modelName
		}
		log.Printf("analyzer backend: gliner-flat (model=%s, onnx=%s, threshold=%.2f)", modelName, onnxPath, threshold)
		return anonde.DefaultAnalyzerEngineWithGLiNERFlatConfig(cfg), "gliner-flat", modelName
	default:
		log.Fatalf("unsupported ANALYZER_BACKEND=%q (valid: patterns, gliner, gliner-flat)", backend)
		return nil, "", ""
	}
}

// glinerPoolSizeFromEnv parses an integer pool size from the named env
// var. Returns 1 (single recognizer, no pool) when unset, malformed,
// or ≤ 0. A malformed value is logged but does NOT log.Fatalf,
// matching the GLINER_THRESHOLD precedent so a typo doesn't keep the
// server from booting; the operator gets the warning in startup logs
// and falls through to single-recognizer behaviour. Used by
// GLINER_POOL_SIZE for the gliner / gliner-flat backends.
func glinerPoolSizeFromEnv(key string) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 1
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		log.Printf("%s=%q ignored: %v (falling back to single recognizer)", key, raw, err)
		return 1
	}
	if n <= 0 {
		return 1
	}
	return n
}

// glinerThresholdFromEnv parses GLINER_THRESHOLD into a float. Zero means
// "use the recognizer's compiled-in default" (currently 0.40). Threshold
// is the highest-impact GLiNER knob; multilingual variants typically
// need ~0.25, the English base ~0.40. Override without rebuilding via
// the env var.
func glinerThresholdFromEnv() float64 {
	raw := strings.TrimSpace(os.Getenv("GLINER_THRESHOLD"))
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		log.Printf("GLINER_THRESHOLD=%q ignored: %v", raw, err)
		return 0
	}
	return v
}

// glinerClassThresholdsFromEnv builds the GLiNER per-class threshold
// override map from env (GLINER_{PERSON,ORG,LOCATION,NRP}_THRESHOLD). Each
// value is used DIRECTLY (not min()'d), so an operator can RAISE a noisy
// fuzzy class above its recall-tuned floor to cut FPs. GLINER_STRICT=1
// applies the bench-picked STRICT floors (PERSON 0.50, ORG/LOC/NRP 0.55)
// for any class without an explicit override. Unset (and no STRICT) → nil;
// malformed values are logged and ignored (fails open).
func glinerClassThresholdsFromEnv() map[string]float64 {
	strict := boolFromEnv("GLINER_STRICT", false)
	out := map[string]float64{}
	type knob struct {
		env, canonical string
		strictFloor    float64
	}
	for _, k := range []knob{
		{"GLINER_PERSON_THRESHOLD", "PERSON", 0.50},
		{"GLINER_ORG_THRESHOLD", "ORGANIZATION", 0.55},
		{"GLINER_LOCATION_THRESHOLD", "LOCATION", 0.55},
		{"GLINER_NRP_THRESHOLD", "NRP", 0.55},
	} {
		if raw := strings.TrimSpace(os.Getenv(k.env)); raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || v <= 0 {
				log.Printf("%s=%q ignored: %v", k.env, raw, err)
			} else {
				out[k.canonical] = v
				continue
			}
		}
		if strict {
			out[k.canonical] = k.strictFloor
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// glinerSpanFilterFromEnv builds the GLiNER post-filter. The money guard
// (currency amounts are never a PII ID) is always on for the NER path.
// GLINER_LABEL_SET=legal applies the legal precision profile (role stoplist
// + statute/exhibit suppressor + shapes) by default; GLINER_LABEL_SET=clinical
// applies the clinical precision profile (multilingual role/field/department
// stoplist + department-context gate) by default — both leak-safe on their
// corpora. For other label sets the broader structural shape filter is
// opt-in (GLINER_SPAN_FILTER / GLINER_STRICT), since it overlaps gold on
// PII-dense corpora. GLINER_STOPLIST appends extra denylist terms.
func glinerSpanFilterFromEnv() recognizers.SpanFilterConfig {
	var extra []string
	if raw := strings.TrimSpace(os.Getenv("GLINER_STOPLIST")); raw != "" {
		for _, t := range strings.Split(raw, ",") {
			if t = strings.TrimSpace(t); t != "" {
				extra = append(extra, t)
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GLINER_LABEL_SET"))) {
	case "legal":
		return recognizers.LegalSpanFilter(extra...)
	case "clinical":
		return recognizers.ClinicalSpanFilter(extra...)
	}
	if boolFromEnv("GLINER_SPAN_FILTER", false) || boolFromEnv("GLINER_STRICT", false) {
		return recognizers.StrictSpanFilter(extra...)
	}
	return recognizers.MoneyGuardFilter()
}

// glinerLabelSetFromEnv selects the GLiNER label list + its label→entity map
// from GLINER_LABEL_SET. chat is the default (unset/empty/default/unrecognised
// → nil,nil, which the library's empty-Labels fallback resolves to the chat
// DefaultPIILabels); clinical|finance|legal pin the matching
// recognizers.*PIILabels set. Mirrors the bench runner's resolveLabelSet.
func glinerLabelSetFromEnv() ([]string, map[string]string) {
	switch set := strings.ToLower(strings.TrimSpace(os.Getenv("GLINER_LABEL_SET"))); set {
	case "", "chat", "default":
		return nil, nil
	case "clinical":
		log.Printf("gliner label set: clinical (ClinicalPIILabels; AGE/PROFESSION/DATE + clinical/German-insurance labels)")
		return recognizers.ClinicalPIILabels, recognizers.ClinicalLabelToEntity
	case "finance":
		log.Printf("gliner label set: finance (FinancePIILabels; bank/routing/IBAN/SWIFT, card+CVV, tax IDs, account/transaction IDs)")
		return recognizers.FinancePIILabels, recognizers.FinancePIILabelToEntity
	case "legal":
		log.Printf("gliner label set: legal (LegalPIILabels; identity+geography, DATE/DOB kept, case/docket/matter/contract/bar IDs, court, parties)")
		return recognizers.LegalPIILabels, recognizers.LegalPIILabelToEntity
	default:
		log.Printf("GLINER_LABEL_SET=%q not recognised (valid: chat, clinical, finance, legal); defaulting to chat", set)
		return nil, nil
	}
}

// glinerOnnxFileFromEnv resolves which ONNX export of the GLiNER model
// to load. The GLiNER HF repos ship multiple quantization variants of
// the same weights; the choice is a recall / size / latency trade-off.
//
// Two env vars, in precedence order:
//
//   - GLINER_ONNX_FILE; explicit in-repo path (e.g. "onnx/model.onnx").
//     The escape hatch: use it for any repo whose file layout doesn't
//     match the convenience names below.
//   - GLINER_QUANT; convenience selector: "int8" | "fp16" | "fp32".
//     Maps to the conventional filenames in the knowledgator and
//     onnx-community GLiNER repos. FP32 is the default; production
//     ships full precision because the bench matrix proved INT8
//     uniformly depresses recall (Σ ALL leak 20.7% FP32 vs 26.6% INT8).
//
// Recall context: INT8 quantization uniformly depresses GLiNER's span
// logits (~0.18 in sigmoid space vs the FP32 weights). On clean
// saturated text this is invisible, but on lower-confidence multilingual
// legal / clinical corpora it pushes a band of true spans below the
// 0.40 threshold and leaks PII. Memory-constrained deployments that
// need a smaller model (the INT8 ONNX file is a fraction of the FP32 one)
// can opt back into INT8 with GLINER_QUANT=int8 and accept the recall
// cost.
// See bench/probes/fp32_vs_int8/REPORT.md.
func glinerOnnxFileFromEnv(modelName string) string {
	// Explicit path wins outright.
	if raw := strings.TrimSpace(os.Getenv("GLINER_ONNX_FILE")); raw != "" {
		return raw
	}

	// onnx-community repos name the int8 build "model_quantized.onnx";
	// the knowledgator pii-base repo names it "model_quint8.onnx".
	int8Name := "onnx/model_quantized.onnx"
	if strings.Contains(strings.ToLower(modelName), "knowledgator") {
		int8Name = "onnx/model_quint8.onnx"
	}

	quant := strings.ToLower(strings.TrimSpace(os.Getenv("GLINER_QUANT")))
	switch quant {
	case "", "fp32", "float32", "full":
		// FP32 is the production default: the matrix proved INT8
		// uniformly depresses recall vs full precision (Σ ALL leak
		// 20.7% FP32 vs 26.6% INT8 across 30 corpora × 5 languages).
		// The FP32 file makes the image larger; small price for a
		// 6pp better leak rate.
		return "onnx/model.onnx"
	case "int8", "quint8", "quantized":
		// Opt-in for memory-constrained deployments: the INT8 build
		// is ~196 MB on disk vs ~370 MB for FP32, but leaks more PII
		// on multilingual legal / clinical text. Use only when image
		// size is the binding constraint.
		return int8Name
	case "fp16", "float16":
		// CAVEAT: knowledgator/gliner-pii-base-v1.0's shipped
		// model_fp16.onnx currently has an onnxruntime-incompatible
		// graph; onnxruntime rejects it on session create with a
		// "Type Error: Type (tensor(float16)) of output arg ... Cast
		// ..." failure, and the GLiNER recognizer then silently falls
		// back to patterns-only. The mapping is kept (a future fixed
		// FP16 export from the upstream repo may load cleanly), but as
		// of now GLINER_QUANT=fp16 does NOT work for this model; use
		// fp32 (the default) for the full-precision build.
		return "onnx/model_fp16.onnx"
	default:
		log.Printf("GLINER_QUANT=%q not recognised (valid: fp32, int8, fp16); defaulting to fp32", quant)
		return "onnx/model.onnx"
	}
}

// selectStoreBackend picks the Vault + Store implementations based on
// STORE_BACKEND. Default is "memory" so existing dev / library users
// see no behaviour change.
//
// "bbolt" path resolution, in precedence order:
//
//  1. ANONDE_DATA_DIR/anonde.db — the anchor; same env var the
//     telemetry install_id resolver honours, so a single mounted
//     volume holds both files with a flat layout. This is what the
//     shipped Docker images use.
//  2. "anonde.db" in the process CWD — the bare-binary / library
//     fallback when no anchor is set.
//
// At-rest encryption is opt-in: set ANONDE_VAULT_KEY to a base64
// 32-byte key to enable AES-256-GCM, otherwise vault values are
// stored as plaintext JSON. We log loudly when encryption is off so
// an operator can't miss that the file holds raw PII.
//
// Returns the impls plus a `close` that the caller defers; this owns
// the bbolt *DB lifecycle when it's in play. The two adapters share
// the same DB file, so the close function flushes both buckets.
func selectStoreBackend(vaultTTL, storeTTL time.Duration) (core.Vault, core.Store, string, func()) {
	backend := strings.ToLower(strings.TrimSpace(getenvDefault("STORE_BACKEND", "memory")))
	switch backend {
	case "memory":
		return store.NewMemoryVaultWithTTL(vaultTTL),
			store.NewMemoryStoreWithTTL(storeTTL),
			"memory",
			func() {}
	case "bbolt":
		path := resolveBoltPath()
		var key []byte
		if strings.TrimSpace(os.Getenv("ANONDE_VAULT_KEY")) != "" {
			var err error
			key, err = store.LoadVaultKey()
			if err != nil {
				log.Fatalf("STORE_BACKEND=bbolt: %v", err)
			}
		} else {
			log.Printf("STORE_BACKEND=bbolt: ANONDE_VAULT_KEY not set; vault + store records (incl. PDF originals) stored UNENCRYPTED at %s", path)
		}
		db, err := store.OpenDB(path)
		if err != nil {
			log.Fatalf("open bbolt db: %v", err)
		}
		boltVault, err := store.NewBoltVault(db, vaultTTL, key)
		if err != nil {
			_ = db.Close()
			log.Fatalf("init bolt vault: %v", err)
		}
		// Same key as the vault: when set, store-record bodies (including
		// PDF original bytes) are AES-256-GCM sealed at rest, closing the
		// gap where a vault key encrypted only the vault bucket.
		anonStore, err := store.NewBoltStore(db, storeTTL, key)
		if err != nil {
			_ = db.Close()
			log.Fatalf("init bolt store: %v", err)
		}

		// LRU cache in front of the vault to absorb the N-token-per-
		// reveal read amplification. Default 10k entries (~2 MB of
		// VaultEntry structs); ANONDE_VAULT_CACHE_SIZE=0 disables the
		// wrapper entirely and serves all reads through bbolt.
		cacheSize := intFromEnv("ANONDE_VAULT_CACHE_SIZE", 10_000)
		// Pass vaultTTL so a cached hit can't outlive the vault TTL that
		// expired the underlying row.
		vault := store.NewCachedVaultWithTTL(boltVault, cacheSize, vaultTTL)
		label := "bbolt:" + path
		if key == nil {
			label += " (plaintext)"
		} else {
			label += " (aes256gcm)"
		}
		if cacheSize > 0 {
			label += " (lru=" + strconv.Itoa(cacheSize) + ")"
		}
		return vault, anonStore, label, func() {
			_ = boltVault.Close()
			_ = anonStore.Close()
			_ = db.Close()
		}
	default:
		log.Fatalf("unsupported STORE_BACKEND=%q (valid: memory, bbolt)", backend)
		return nil, nil, "", func() {}
	}
}

// resolveBoltPath implements the bbolt path precedence documented on
// selectStoreBackend: ANONDE_DATA_DIR/anonde.db when the anchor is
// set, falling back to "anonde.db" in the process CWD.
//
// The anchor matches the telemetry install_id layout so one mounted
// volume (typically /var/lib/anonde in the shipped images) holds
// both files with no subdirectory nesting and only one env var for
// operators to remember.
func resolveBoltPath() string {
	if anchor := strings.TrimSpace(os.Getenv("ANONDE_DATA_DIR")); anchor != "" {
		return anchor + string(os.PathSeparator) + "anonde.db"
	}
	return "anonde.db"
}

func durationFromEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		log.Fatalf("invalid duration for %s=%q: %v", key, raw, err)
	}
	return parsed
}

func intFromEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		log.Fatalf("invalid integer for %s=%q: %v", key, raw, err)
	}
	if n < 0 {
		log.Fatalf("invalid integer for %s=%d: must be >= 0", key, n)
	}
	return n
}

func bytesFromEnv(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		log.Fatalf("invalid byte count for %s=%q: %v", key, raw, err)
	}
	if n < 0 {
		log.Fatalf("invalid byte count for %s=%d: must be >= 0", key, n)
	}
	return n
}

func getenvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
