package recognizers_test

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

// Shared helpers (genEngineCfg, genEngineWithoutL9, genAssertNoCoverageLoss)
// live in uuid_engine_test.go.

func TestGeoEngine_FoundAndWholePairCovered(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	for _, c := range []struct{ text, want string }{
		{"Coordinates: 52.520008, 13.404954", "52.520008, 13.404954"},
		// USZipRecognizer fires on the five-digit fraction "72652" (0.55).
		// The pair starts earlier and keeps the tie, so both numbers stay
		// covered by one finding.
		{"Geokoordinaten: [53.5519, 8.72652]", "53.5519, 8.72652"},
		{"Ort: 49.92471, 8.38813, Zeit 19:39", "49.92471, 8.38813"},
		{"40°26'46\"N 79°58'56\"W", "40°26'46\"N 79°58'56\"W"},
		{"geo:52.520008,13.404954;u=35", "geo:52.520008,13.404954;u=35"},
	} {
		fs, err := eng.Analyze(context.Background(), c.text, genEngineCfg)
		if err != nil {
			t.Fatal(err)
		}
		ws := strings.Index(c.text, c.want)
		pair := analyzer.RecognizerResult{Start: ws, End: ws + len(c.want)}
		ok := false
		for _, f := range fs {
			if f.EntityType == "GEO_COORDINATES" && f.Start == pair.Start && f.End == pair.End {
				ok = true
			} else if f.Overlaps(pair) {
				t.Errorf("%q: another finding overlaps the pair: %+v", c.text, f)
			}
		}
		if !ok {
			t.Errorf("%q: want GEO_COORDINATES %q, got %+v", c.text, c.want, fs)
		}
	}
}

// TestGeoEngine_URLWins: coordinates inside a maps link (with a cue word
// nearby) must not shrink the URL finding to the pair.
func TestGeoEngine_URLWins(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	const url = "https://maps.example.com/?q=52.520008,13.404954"
	text := "location: " + url + " (shared)"
	fs, err := eng.Analyze(context.Background(), text, genEngineCfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 || fs[0].EntityType != "URL" || text[fs[0].Start:fs[0].End] != url {
		t.Fatalf("want one URL %q, got %+v", url, fs)
	}
}

// TestGeoEngine_NoCoverageLoss is the leak guard for GEO_COORDINATES, over
// random coordinates in prose, address, URL, JSON and log templates.
func TestGeoEngine_NoCoverageLoss(t *testing.T) {
	with, without := anonde.DefaultAnalyzerEngine(), genEngineWithoutL9()
	templates := []string{
		"Coordinates: %s",
		"GPS %s at 10:00",
		"location: [%s]",
		"Standort: %s, Hauptstr. 8, 10115 Berlin",
		"see https://maps.example.com/?q=%s (location)",
		`{"geolocation": "%s", "zip": "10115"}`,
		"Koordinaten (%s) laut Protokoll vom 21.12.2026",
		"Tel. 030-1234567, Ort: %s",
		"%s",
	}
	rng := rand.New(rand.NewSource(13))
	for i := 0; i < 900; i++ {
		prec := 4 + rng.Intn(3)
		pair := fmt.Sprintf("%.*f, %.*f", prec, rng.Float64()*180-90, prec, rng.Float64()*360-180)
		text := fmt.Sprintf(templates[i%len(templates)], pair)
		for _, thr := range []float64{0, 0.3} {
			cfg := genEngineCfg
			cfg.ScoreThreshold = thr
			genAssertNoCoverageLoss(t, with, without, text, cfg)
		}
	}
}

func TestGeoEngine_Deterministic(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	text := "Geokoordinaten: [53.5519, 8.72652]; Gipfel 47°25'N 10°59'E; lat=48.13715 lng=11.57612"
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
