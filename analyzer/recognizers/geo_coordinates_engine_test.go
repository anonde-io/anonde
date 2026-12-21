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
		{"Ort: 49.9247, 8.3881, Zeit 19:39", "49.9247, 8.3881"},
		{"41°19'39\"N 72°56'50\"W", "41°19'39\"N 72°56'50\""},
		{"geo:52.520008,13.404954;u=35", "geo:52.520008,13.404954;u=35"},
		// The trailing hemisphere letter is left out of the span, so the
		// street-directional match "W Mount Rainier" does not overlap it.
		{"The cabin is at 46.8523° N, 121.7603° W Mount Rainier side.", "46.8523° N, 121.7603°"},
		{"Position: 51.5074° N, 0.1278° W\nWeather: sunny", "51.5074° N, 0.1278°"},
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

// TestGeoEngine_ZipInFraction: USZipRecognizer fires on a five-digit
// fraction (the "61982" of "8.61982") at 0.55, above the geo
// score, so the pair is dropped and only those digits are covered, exactly
// as without this recognizer. Pinned so that a change to either side is a
// deliberate one.
func TestGeoEngine_ZipInFraction(t *testing.T) {
	with, without := anonde.DefaultAnalyzerEngine(), genEngineWithoutL9()
	for _, text := range []string{
		"Geokoordinaten: [53.5143, 8.61982]",
		"Ort: 49.92471, 8.38813, Zeit 19:39",
		// Hemisphere notations with a capitalised word after the letter.
		"The cabin is at 46.85231° N, 121.76032° W Mount Rainier side.",
		"Position: 51.50741° N, 0.12784° W\nWeather: sunny",
		"Summit 41°19'39.12345\"N 72°56'50.54321\"W Hartford",
		"Fundort 47.37689° N, 8.54169° E Zurich, Probe 12",
	} {
		genAssertNoCoverageLoss(t, with, without, text, genEngineCfg)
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

// TestGeoEngine_NoCoverageLoss is the leak guard for GEO_COORDINATES: random
// coordinates in every notation, in prose, address, URL, JSON and log
// templates, including a capitalised word or a line break right after the
// pair. At zero threshold it holds for these templates only: a span scored
// under 0.30 that overlaps a pair loses to it (see genUUIDScore).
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
		"The cabin is at %s Mount Rainier side.",
		"Position: %s\nWeather: sunny",
		"Fundort %s Zurich, Probe 12",
		"Summit %s Pittsburgh",
		`{"type": "Point", "coordinates": [%s]}`,
	}
	ns := func(v float64) string {
		if v < 0 {
			return "S"
		}
		return "N"
	}
	ew := func(v float64) string {
		if v < 0 {
			return "W"
		}
		return "E"
	}
	abs := func(v float64) float64 {
		if v < 0 {
			return -v
		}
		return v
	}
	dms := func(v float64) (int, int, float64) {
		v = abs(v)
		d := int(v)
		m := (v - float64(d)) * 60
		return d, int(m), (m - float64(int(m))) * 60
	}
	rng := rand.New(rand.NewSource(13))
	notations := []func(lat, lon float64, prec int) string{
		func(lat, lon float64, p int) string { return fmt.Sprintf("%.*f, %.*f", p, lat, p, lon) },
		func(lat, lon float64, p int) string { return fmt.Sprintf("%.*f, %.*f", p, lon, p, lat) },
		func(lat, lon float64, p int) string {
			return fmt.Sprintf("%.*f° %s, %.*f° %s", p, abs(lat), ns(lat), p, abs(lon), ew(lon))
		},
		func(lat, lon float64, p int) string {
			return fmt.Sprintf("%.*f%s %.*f%s", p, abs(lat), ns(lat), p, abs(lon), ew(lon))
		},
		func(lat, lon float64, p int) string {
			return fmt.Sprintf("%s %.*f, %s %.*f", ns(lat), p, abs(lat), ew(lon), p, abs(lon))
		},
		func(lat, lon float64, p int) string {
			ld, lm, ls := dms(lat)
			od, om, os := dms(lon)
			return fmt.Sprintf("%d°%d'%.*f\"%s %d°%d'%.*f\"%s", ld, lm, p-3, ls, ns(lat), od, om, p-3, os, ew(lon))
		},
		func(lat, lon float64, p int) string {
			ld, lm, _ := dms(lat)
			od, om, _ := dms(lon)
			return fmt.Sprintf("%s %d° %02d.%03d %s %03d° %02d.%03d", ns(lat), ld, lm, rng.Intn(1000), ew(lon), od, om, rng.Intn(1000))
		},
		func(lat, lon float64, p int) string {
			return fmt.Sprintf("geo:%.*f,%.*f;u=%d", p, lat, p, lon, rng.Intn(100))
		},
		func(lat, lon float64, p int) string { return fmt.Sprintf("lat=%.*f lng=%.*f", p, lat, p, lon) },
	}
	for i := 0; i < 1800; i++ {
		prec := 4 + rng.Intn(3)
		lat, lon := rng.Float64()*180-90, rng.Float64()*360-180
		coord := notations[i%len(notations)](lat, lon, prec)
		text := fmt.Sprintf(templates[(i/len(notations))%len(templates)], coord)
		for _, thr := range []float64{0, 0.3} {
			cfg := genEngineCfg
			cfg.ScoreThreshold = thr
			genAssertNoCoverageLoss(t, with, without, text, cfg)
		}
	}
}

func TestGeoEngine_Deterministic(t *testing.T) {
	eng := anonde.DefaultAnalyzerEngine()
	text := "Geokoordinaten: [53.5143, 8.61982]; Gipfel 47°25'N 10°59'E; lat=48.13715 lng=11.57612"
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
