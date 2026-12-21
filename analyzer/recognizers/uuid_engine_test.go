package recognizers_test

// Engine-level checks for the UUID and GEO_COORDINATES recognizers, run through the real default
// engine (every pattern recognizer, context boost, threshold, conflict
// resolution). External test package so it can import the root package.

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde"
	"github.com/anonde-io/anonde/analyzer"
)

// genEngineCfg mirrors the server defaults (core.Service: RemoveConflicts,
// threshold 0.30).
var genEngineCfg = analyzer.AnalysisConfig{Language: "en", RemoveConflicts: true, ScoreThreshold: 0.3}

// genEngineWithoutL9 is the default engine minus the UUID and GEO recognizers: the
// baseline every coverage check compares against.
func genEngineWithoutL9() *analyzer.AnalyzerEngine {
	e := anonde.DefaultAnalyzerEngine()
	e.Registry.Remove("UUIDRecognizer")
	e.Registry.Remove("GeoCoordinatesRecognizer")
	return e
}

func genCovered(n int, fs []analyzer.RecognizerResult) []bool {
	c := make([]bool, n)
	for _, f := range fs {
		for i := f.Start; i < f.End && i < n; i++ {
			c[i] = true
		}
	}
	return c
}

// genAssertNoCoverageLoss fails if the default engine leaves any byte of text
// uncovered that the engine without the UUID and GEO recognizers covered. A new recognizer may only add
// coverage; RemoveConflicts drops a loser whole, so a badly scored new span
// can un-redact a wider one.
func genAssertNoCoverageLoss(t *testing.T, with, without *analyzer.AnalyzerEngine, text string, cfg analyzer.AnalysisConfig) {
	t.Helper()
	fw, err := with.Analyze(context.Background(), text, cfg)
	if err != nil {
		t.Fatal(err)
	}
	fo, err := without.Analyze(context.Background(), text, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cw, co := genCovered(len(text), fw), genCovered(len(text), fo)
	for i := range co {
		if co[i] && !cw[i] {
			t.Errorf("threshold %.2f: byte %d of %q covered without UUID/GEO, uncovered with them\n with:    %+v\n without: %+v", cfg.ScoreThreshold, i, text, fw, fo)
			return
		}
	}
}

func genTestEngineUUID(rng *rand.Rand) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 32)
	for i := range b {
		b[i] = hex[rng.Intn(16)]
	}
	b[12] = "12345678"[rng.Intn(8)]
	b[16] = "89ab"[rng.Intn(4)]
	s := string(b)
	if rng.Intn(4) == 0 {
		s = strings.ToUpper(s)
	}
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

func TestUUIDEngine_FoundInLogsJSONAndProse(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	const u = "c0ffee42-7d1e-4b2a-9f3c-5e8d1a6b4c20"
	for _, tpl := range []string{
		"Request %s failed after retry.",
		`{"request_id":"%s","status":500}`,
		"2026-12-21T10:00:00Z ERROR trace_id=%s msg=timeout",
		"Der Vorgang %s wurde abgeschlossen.",
		"urn:uuid:%s",
	} {
		text := fmt.Sprintf(tpl, u)
		fs, err := eng.Analyze(context.Background(), text, genEngineCfg)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range fs {
			if f.EntityType == "UUID" && text[f.Start:f.End] == u {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: no UUID finding, got %+v", text, fs)
		}
	}
}

// TestUUIDEngine_WiderSpansWin: a UUID inside a URL or an email local part
// must not shrink that finding to the UUID.
func TestUUIDEngine_WiderSpansWin(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	const u = "c0ffee42-7d1e-4b2a-9f3c-5e8d1a6b4c20"
	for _, c := range []struct{ text, wide, entity string }{
		{"see https://api.example.com/v1/users/" + u + "/orders now", "https://api.example.com/v1/users/" + u + "/orders", "URL"},
		{"uuid link https://example.org/" + u, "https://example.org/" + u, "URL"},
		{"mail " + u + "@example.com today", u + "@example.com", "EMAIL_ADDRESS"},
	} {
		fs, err := eng.Analyze(context.Background(), c.text, genEngineCfg)
		if err != nil {
			t.Fatal(err)
		}
		ok := false
		for _, f := range fs {
			if f.EntityType == c.entity && c.text[f.Start:f.End] == c.wide {
				ok = true
			}
			if f.EntityType == "UUID" {
				t.Errorf("%q: UUID finding survived inside %s: %+v", c.text, c.entity, fs)
			}
		}
		if !ok {
			t.Errorf("%q: want %s %q, got %+v", c.text, c.entity, c.wide, fs)
		}
	}
}

// TestUUIDEngine_SecretContext records the SECRET interplay. SecretRecognizer
// deliberately rejects an exact UUID value after a secret keyword
// (isPlausibleSecretValue), so a UUID-shaped api key is reported as UUID; a
// longer secret value that merely starts with a UUID stays one SECRET span.
func TestUUIDEngine_SecretContext(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	const u = "c0ffee42-7d1e-4b2a-9f3c-5e8d1a6b4c20"
	cases := []struct{ text, span, entity string }{
		{"api_key=" + u, u, "UUID"},
		{"token: " + u, u, "UUID"},
		{"token=" + u + ".Zm9vYmFyYmF6cXV4", u + ".Zm9vYmFyYmF6cXV4", "SECRET"},
	}
	for _, c := range cases {
		fs, err := eng.Analyze(context.Background(), c.text, genEngineCfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(fs) != 1 || fs[0].EntityType != c.entity || c.text[fs[0].Start:fs[0].End] != c.span {
			t.Errorf("%q: want one %s %q, got %+v", c.text, c.entity, c.span, fs)
		}
	}
}

// TestUUIDEngine_NoCoverageLoss is the leak guard: over random UUIDs in log,
// URL, JSON, email and prose templates, the engine with the UUID and GEO recognizers covers every byte
// the engine without it covered, at the server threshold and, for these
// templates, at zero. Below the server threshold the guarantee is not
// general: a span scored under 0.30 that overlaps a UUID loses to it (see
// genUUIDScore).
func TestUUIDEngine_NoCoverageLoss(t *testing.T) {
	with, without := anonde.DefaultAnalyzerEngine(), genEngineWithoutL9()
	templates := []string{
		"Request id %s failed after retry.",
		"uuid: %s",
		`{"user_id":"%s","status":"ok"}`,
		"api_key=%s",
		"token=%s.c2lnbmF0dXJlLXBhcnQ",
		"https://api.example.com/v1/users/%s/orders",
		"GET /users/%s HTTP/1.1 200",
		"%s@example.com",
		"pvc-%s",
		"urn:uuid:%s",
		"account %s",
		"2026-12-21 18:48:33+02 %s software update",
		"Telefon %s",
		"Der Vorgang %s wurde abgeschlossen.",
	}
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 1200; i++ {
		text := fmt.Sprintf(templates[i%len(templates)], genTestEngineUUID(rng))
		for _, thr := range []float64{0, 0.3} {
			cfg := genEngineCfg
			cfg.ScoreThreshold = thr
			genAssertNoCoverageLoss(t, with, without, text, cfg)
		}
	}
}

// TestUUIDEngine_Deterministic: recognizers run concurrently and the sort is
// not stable, so an exact tie would flip between runs. Repeat and compare.
func TestUUIDEngine_Deterministic(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	text := "2026-12-21 18:48:33+02 ec7d9023-6416-4be0-943e-6dd1685e9862 update; " +
		"see https://api.example.com/u/0d2c4f6a-8b1e-4c3d-a5f7-9e0b1c2d3e4f and api_key=7f8e9d0c-1b2a-4394-8576-a5b4c3d2e1f0"
	first, err := eng.Analyze(context.Background(), text, genEngineCfg)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		again, _ := eng.Analyze(context.Background(), text, genEngineCfg)
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs:\n %+v\n %+v", i, first, again)
		}
	}
}
