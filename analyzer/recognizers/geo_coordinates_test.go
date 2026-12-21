package recognizers

import (
	"context"
	"reflect"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// Coordinates in these tests are arbitrary points chosen for their shape
// (precision, sign, notation); none is tied to a person.

func genTestGeoSpans(t *testing.T, text string) []string {
	t.Helper()
	res, err := NewGeoCoordinatesRecognizer().Analyze(context.Background(), text, nil, "en")
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	var out []string
	for _, r := range res {
		if r.EntityType != "GEO_COORDINATES" || r.RecognizerName != "GeoCoordinatesRecognizer" || r.Score != genGeoScore {
			t.Fatalf("unexpected result %+v", r)
		}
		out = append(out, text[r.Start:r.End])
	}
	return out
}

func genTestGeoExpect(t *testing.T, cases map[string][]string) {
	t.Helper()
	for text, want := range cases {
		got := genTestGeoSpans(t, text)
		if len(want) == 0 && len(got) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got  %q\n want %q", text, got, want)
		}
	}
}

func TestGeo_BarePairNeedsContext(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		// With a coordinate word nearby, in several languages.
		"Coordinates: 52.520008, 13.404954":           {"52.520008, 13.404954"},
		"GPS: -33.868820, 151.209290 at 10:00":        {"-33.868820, 151.209290"},
		"location: [40.712776, -74.005974]":           {"40.712776, -74.005974"},
		"Geokoordinaten: [53.5519, 8.72652]":          {"53.5519, 8.72652"},
		"Standort 48.1372,11.5756 laut Fahrtenbuch":   {"48.1372,11.5756"},
		"Coordonnées GPS : 45.7640, 4.8357":           {"45.7640, 4.8357"},
		"Coordenadas geográficas: 40.4168, -3.7038":   {"40.4168, -3.7038"},
		"Coordinate: 41.9028, 12.4964":                {"41.9028, 12.4964"},
		"lat/lng −22.9068, −43.1729":                  {"−22.9068, −43.1729"},
		`"geolocation": "50.7873, -0.8048"`:           {"50.7873, -0.8048"},
		"latitude, longitude = 90.0000, 180.0000":     {"90.0000, 180.0000"},
		"Koordinaten: 52.5200°, 13.4050° (WGS 84)":    {"52.5200°, 13.4050°"},
		"GPS fix -0.2298, 36.8219 (near the equator)": {"-0.2298, 36.8219"},
		"Ort: 49.2692 ,  8.8389":                      {"49.2692 ,  8.8389"},
		// Without one, never.
		"52.520008, 13.404954":                          nil,
		"The values were 52.520008, 13.404954 overall.": nil,
		"Messwerte 48.1372, 11.5756 mmol/l":             nil,
	})
}

func TestGeo_BarePairNegatives(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		// Prices, versions, scores, measurements: even with a cue word.
		"location prices: 12.99, 4.50":                        nil,
		"GPS firmware version 1.2.3, 2.3.4":                   nil,
		"location score 0.8734, 0.9123":                       nil,
		"location embedding [0.1234, 1.5678, 2.9012, 3.3456]": nil,
		"coordinates (x, y, z): 12.3456, 45.6789, 78.9012":    nil,
		"location: 1.2345, 6.7890, 2.3456 (three values)":     nil,
		"GPS 12.345, 45.678":                                  nil, // three decimals: below the floor
		"location 91.12345, 10.12345":                         nil, // latitude out of range
		"location 45.12345, 181.12345":                        nil, // longitude out of range
		"location 90.0001, 10.0000":                           nil, // 90 only with a zero fraction
		"location -180.0001, 10.0000":                         nil,
		"GPS: 0.0000, 0.0000 (no fix)":                        nil, // null island
		"location x52.5200, 13.4050":                          nil, // glued to a letter
		"location 52.5200, 13.4050.7":                         nil, // number continues
		"location 52.5200, 13.4050abc":                        nil,
		"location 1.52.5200, 13.4050":                         nil, // part of a dotted number
		"GPS log 192.168.0.1, 10.0.0.1":                       nil, // IP addresses
		"Lage: 2026-12-21, 10:15:30.1234, 12:00":              nil,
		"coordinates\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n52.5200, 13.4050": nil, // cue outside the window
	})
}

func TestGeo_DecimalWithHemisphere(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		"40.4461° N, 79.9822° W":         {"40.4461° N, 79.9822° W"},
		"40.4461°N 79.9822°W":            {"40.4461°N 79.9822°W"},
		"at 33.86 S 151.20 E today":      {"33.86 S 151.20 E"},
		"N 52.5200 E 13.4050":            {"N 52.5200 E 13.4050"},
		"Pos. S 22.9068, W 43.1729.":     {"S 22.9068, W 43.1729"},
		"52,5200° N, 13,4050° O":         {"52,5200° N, 13,4050° O"},
		"48.85° N, 2.35° E is a centre":  {"48.85° N, 2.35° E"},
		"12.50 s, 30.25 w":               nil, // hemisphere letters must be uppercase
		"91.0000° N, 10.0000° E":         nil,
		"45.0000° N, 180.5000° E":        nil,
		"52.5 N 13.4 E":                  nil, // one decimal: below the floor
		"SIZE 12.50 / W 32.00":           nil,
		"IN 52.5200 E 13.4050":           nil, // "N" is the tail of a word
		"40.4461° N, 79.9822° Wednesday": nil, // hemisphere glued to a word
	})
}

func TestGeo_DegreesMinutesSeconds(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		`40°26'46"N 79°58'56"W`:                  {`40°26'46"N 79°58'56"W`},
		"52°31′12″N 13°24′18″E":                  {"52°31′12″N 13°24′18″E"},
		"52° 31′ 12.5″ N, 13° 24′ 18.25″ E":      {"52° 31′ 12.5″ N, 13° 24′ 18.25″ E"},
		"40º 26' 46'' N 3º 42' 11'' O":           {"40º 26' 46'' N 3º 42' 11'' O"},
		"Gipfel bei 47°25’N 10°59’O, 2962 m":     {"47°25’N 10°59’O"},
		"N 52° 31.200 E 013° 24.300":             {"N 52° 31.200 E 013° 24.300"},
		"N 52° 31.200' E 013° 24.300'":           {"N 52° 31.200' E 013° 24.300'"},
		"S 33° 52.128′, E 151° 12.558′":          {"S 33° 52.128′, E 151° 12.558′"},
		"52°61'N 13°24'E":                        nil, // minutes ≥ 60
		`52°31'60"N 13°24'18"E`:                  nil, // seconds ≥ 60
		"90°30'N 13°24'E":                        nil, // 90° only with zero minutes
		"45°10'N 180°01'E":                       nil,
		"0°0'N 0°0'E":                            nil,
		"95°10'N 13°24'E":                        nil,
		"The angle was 45°30' and 12°15'.":       nil, // no hemisphere letters
		"Heute 21°C, gestern 19°C, Wind 12 km/h": nil,
	})
}

func TestGeo_URI(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		"geo:52.520008,13.404954":                        {"geo:52.520008,13.404954"},
		"Open geo:-33.8688,151.2093;u=35 in maps.":       {"geo:-33.8688,151.2093;u=35"},
		"GEO:48.2,16.37,183;crs=wgs84;u=20":              {"GEO:48.2,16.37,183;crs=wgs84;u=20"},
		"<a href=\"geo:40.7128,-74.0060\">here</a>":      {"geo:40.7128,-74.0060"},
		"meet at geo:51.5074,-0.1278.":                   {"geo:51.5074,-0.1278"},
		"geo:91,10":                                      nil,
		"geo:10,181":                                     nil,
		"geo:0,0":                                        nil,
		"ageo:52.52,13.40":                               nil,
		"geo:52.52,13.40x":                               nil,
		"location geo:52.5200,13.4050 (shared from app)": {"geo:52.5200,13.4050"},
	})
}

func TestGeo_KeyedPairs(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		"lat=48.137154 lng=11.576124":                                   {"48.137154", "11.576124"},
		`{"lat": 48.137154, "lon": 11.576124}`:                          {"48.137154", "11.576124"},
		`{"latitude": "-33.86", "longitude": "151.21"}`:                 {"-33.86", "151.21"},
		"gps_lat=52.5200 gps_lon=13.4050":                               {"52.5200", "13.4050"},
		"location.lng: -74.0060, location.lat: 40.7128":                 {"-74.0060", "40.7128"},
		"LAT: 51.50 LON: -0.12":                                         {"51.50", "-0.12"},
		"lat=48.137154 status=ok":                                       nil, // one key alone
		"p99 lat=12.345 p50 lat=3.210":                                  nil, // latency, no longitude key
		"long=1.0850 short=1.0849":                                      nil, // "long" is not a key
		"flat=12.34 lon=13.45":                                          nil, // "flat" is not "lat"
		"lat=95.1234 lon=13.4050":                                       nil, // out-of-range latitude: no valid pair
		"lat=0.00 lon=0.00":                                             nil,
		"lat=48.137154 " + string(make([]byte, 100)) + " lon=11.576124": nil, // keys too far apart
	})
}

// TestGeo_MultibyteOffsets checks that spans land on the coordinates and on
// UTF-8 boundaries when the text and the notation contain multibyte runes.
func TestGeo_MultibyteOffsets(t *testing.T) {
	const want = "52°31′12″N 13°24′18″E"
	text := "Übergabe in Köln → " + want + " ✓"
	res, _ := NewGeoCoordinatesRecognizer().Analyze(context.Background(), text, nil, "de")
	if len(res) != 1 {
		t.Fatalf("%d results", len(res))
	}
	if got := text[res[0].Start:res[0].End]; got != want {
		t.Fatalf("span %q, want %q", got, want)
	}
}

func TestGeo_OneFindingPerLocation(t *testing.T) {
	// The geo URI and the bare pair inside it both match; one merged span.
	got := genTestGeoSpans(t, "GPS geo:52.5200,13.4050;u=10")
	if len(got) != 1 || got[0] != "geo:52.5200,13.4050;u=10" {
		t.Fatalf("got %q", got)
	}
}

func TestGeo_NoContextBoost(t *testing.T) {
	var rec analyzer.EntityRecognizer = NewGeoCoordinatesRecognizer()
	if _, ok := rec.(analyzer.ContextProvider); ok {
		t.Fatal("GeoCoordinatesRecognizer implements ContextProvider; a boosted pair can evict a containing URL")
	}
	if rec.Name() != "GeoCoordinatesRecognizer" || rec.SupportedEntities()[0] != "GEO_COORDINATES" || rec.SupportedLanguages()[0] != "*" {
		t.Fatalf("identity: %s %v %v", rec.Name(), rec.SupportedEntities(), rec.SupportedLanguages())
	}
}

func TestGeo_EmptyAndDigitFree(t *testing.T) {
	for _, text := range []string{"", "no digits here at all, latitude longitude"} {
		if got := genTestGeoSpans(t, text); len(got) != 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
}
