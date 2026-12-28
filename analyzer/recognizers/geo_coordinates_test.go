package recognizers

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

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
		"Geokoordinaten: [53.5143, 8.61982]":          {"53.5143, 8.61982"},
		"Standort 48.1372,11.5756 laut Fahrtenbuch":   {"48.1372,11.5756"},
		"Coordonnées GPS : 45.7640, 4.8357":           {"45.7640, 4.8357"},
		"Coordenadas geográficas: 40.4168, -3.7038":   {"40.4168, -3.7038"},
		"Coordinate: 41.9028, 12.4964":                {"41.9028, 12.4964"},
		"lat/lng −22.9068, −43.1729":                  {"−22.9068, −43.1729"},
		`"geolocation": "50.8214, -0.1372"`:           {"50.8214, -0.1372"},
		"latitude, longitude = -90.0000, -180.0000":   {"-90.0000, -180.0000"},
		"Koordinaten: 52.5200°, 13.4050° (WGS 84)":    {"52.5200°, 13.4050°"},
		"GPS fix -0.2298, 36.8219 (near the equator)": {"-0.2298, 36.8219"},
		"Ort: 48.7731 ,  9.1829":                      {"48.7731 ,  9.1829"},
		// The abbreviations count only as a latitude-longitude couple.
		"lat lon: 52.5200, 13.4050":     {"52.5200, 13.4050"},
		"(lat, lng) = 52.5200, 13.4050": {"52.5200, 13.4050"},
		// GeoJSON positions are longitude first.
		`{"type": "Point", "coordinates": [151.2093, -33.8688]}`: {"151.2093, -33.8688"},
		`"coordinates": [ -122.4194, 37.7749 ]`:                  {"-122.4194, 37.7749"},
		// Without one, never.
		"52.520008, 13.404954":                          nil,
		"The values were 52.520008, 13.404954 overall.": nil,
		"Messwerte 48.1372, 11.5756 mmol/l":             nil,
		// One abbreviation alone is not enough: LON is also London, lat. is
		// also lateral.
		"EUR/USD at LON: 1.0850, 1.0849 close": nil,
		"lat. 12.3456, 45.6789 on the scan":    nil,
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
		"location 92.40817, 10.55023":                         nil, // |lat| > 90, and longitude first only inside "["
		"location 45.61290, 183.20456":                        nil, // |lon| > 180
		"location 90.0001, 10.0000":                           nil, // 90 only with a zero fraction
		"location -180.0001, 10.0000":                         nil,
		"location: [45.1234, 181.1234]":                       nil, // out of range in either order
		"GPS: 0.0000, 0.0000 (no fix)":                        nil, // null island
		"location x52.5200, 13.4050":                          nil, // glued to a letter
		"location 52.5200, 13.4050.7":                         nil, // number continues
		"location 52.5200, 13.4050abc":                        nil,
		"location 1.52.5200, 13.4050":                         nil, // part of a dotted number
		"GPS log 192.168.0.1, 10.0.0.1":                       nil, // IP addresses
		"Lage: 2026-12-21, 10:15:30.1234, 12:00":              nil,
		// A unit or currency after the pair: measurements and prices.
		"Standort A: 1.2345, 1.4567 EUR/kWh":    nil,
		"location: 12.3456, 45.6789 mm":         nil,
		"Standort 48.1372, 11.5756% Auslastung": nil,
		"GPS drift 12.3456, 45.6789 cm":         nil,
		// A zero-padded integer part: dates and phone numbers.
		"Termine vor Ort: 03.2024, 04.2024":              nil,
		"Tel. Standort: 030.12345678, 040.87654321":      nil,
		"Koordinaten: 052.5200, 13.4050":                 nil,
		"location: 0.5432, 36.8219 (a single 0 is fine)": {"0.5432, 36.8219"},
		"coordinates\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n52.5200, 13.4050": nil, // cue outside the window
	})
}

func TestGeo_DecimalWithHemisphere(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		// The span leaves out a hemisphere letter at either end.
		"41.3275° N, 72.9471° W":        {"41.3275° N, 72.9471°"},
		"41.3275°N 72.9471°W":           {"41.3275°N 72.9471°"},
		"at 33.8688 S 151.2093 E today": {"33.8688 S 151.2093"},
		"N 52.5200 E 13.4050":           {"52.5200 E 13.4050"},
		"Pos. S 22.9068, W 43.1729.":    {"22.9068, W 43.1729"},
		"52,5200° N, 13,4050° O":        {"52,5200° N, 13,4050°"},
		"48.85° N, 2.35° E is a centre": {"48.85° N, 2.35°"},
		"N 48.85°, E 2.35°":             {"48.85°, E 2.35°"},
		// Two or three decimals need a degree mark: forces and powers.
		"at 33.86 S 151.20 E today":      nil,
		"Load 12.50 N, 30.25 W":          nil,
		"12.50 N / 30.25 W":              nil,
		"N 12.50, E 30.25 kN":            nil,
		"14.7520 s, 22.4031 w":           nil, // lower-case s / w are seconds and watts, not hemispheres
		"91.0000° N, 10.0000° E":         nil,
		"45.0000° N, 180.5000° E":        nil,
		"52.5 N 13.4 E":                  nil, // one decimal: below the floor
		"SIZE 12.50 / W 32.00":           nil,
		"IN 52.5200 E 13.4050":           nil, // "N" is the tail of a word
		"41.3275° N, 72.9471° Wednesday": nil, // hemisphere glued to a word
	})
}

func TestGeo_DegreesMinutesSeconds(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		`41°19'39"N 72°56'50"W`:                  {`41°19'39"N 72°56'50"`},
		"52°31′12″N 13°24′18″E":                  {"52°31′12″N 13°24′18″"},
		"52° 31′ 12.5″ N, 13° 24′ 18.25″ E":      {"52° 31′ 12.5″ N, 13° 24′ 18.25″"},
		"40º 26' 46'' N 3º 42' 11'' O":           {"40º 26' 46'' N 3º 42' 11''"},
		"Gipfel bei 47°25’N 10°59’O, 2962 m":     {"47°25’N 10°59’"},
		"N 52° 31.200 E 013° 24.300":             {"52° 31.200 E 013° 24.300"},
		"N 52° 31.200' E 013° 24.300'":           {"52° 31.200' E 013° 24.300'"},
		"S 33° 52.128′, E 151° 12.558′":          {"33° 52.128′, E 151° 12.558′"},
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
		"<a href=\"geo:40.6892,-74.0445\">here</a>":      {"geo:40.6892,-74.0445"},
		"meet at geo:51.5074,-0.1278.":                   {"geo:51.5074,-0.1278"},
		"geo:91,10":                                      nil,
		"geo:10,181":                                     nil,
		"geo:0.000,0.000;u=5":                            nil, // null island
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
		"location.lng: -74.0445, location.lat: 40.6892":                 {"-74.0445", "40.6892"},
		"LAT: 51.50 LON: -0.12":                                         {"51.50", "-0.12"},
		"lat=48.137154 status=ok":                                       nil, // one key alone
		"p99 lat=12.345 p50 lat=3.210":                                  nil, // latency, no longitude key
		"long=1.0850 short=1.0849":                                      nil, // no latitude key
		"flat=12.34 lon=13.45":                                          nil, // "flat" is not "lat"
		"lat=95.1234 lon=13.4050":                                       nil, // out-of-range latitude: no valid pair
		"lat=0.00 lon=0.00":                                             nil,
		"lat: 0.5000 lon: 0.2500":                                       nil, // both below 1: scores, offsets
		"lat: 0.5000 lon: 12.2500":                                      {"0.5000", "12.2500"},
		"lat=48.137154 " + string(make([]byte, 100)) + " lon=11.576124": nil, // keys too far apart
	})
}

// TestGeo_MultibyteOffsets checks that spans land on the coordinates and on
// UTF-8 boundaries when the text and the notation contain multibyte runes.
func TestGeo_MultibyteOffsets(t *testing.T) {
	const want = "52°31′12″N 13°24′18″"
	text := "Übergabe in Köln → " + want + "E ✓"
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

// TestGeo_KeyedPairsLinear: pairing keyed values must stay linear in the
// number of keys, or a large JSON body full of lat/lon keys stalls a request.
// Four times the keys must take well under sixteen times as long (the
// quadratic ratio). Best of three runs per size, so a scheduler hiccup or the
// race detector's constant slowdown does not decide the outcome.
func TestGeo_KeyedPairsLinear(t *testing.T) {
	input := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "lat=%d.%04d ", 10+i%70, i%10000)
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "lon=%d.%04d ", 10+i%170, i%10000)
		}
		return b.String()
	}
	best := func(text string) time.Duration {
		var fastest time.Duration
		for i := 0; i < 3; i++ {
			start := time.Now()
			got := genGeoKeyed(text)
			d := time.Since(start)
			// Only the keys at the seam (the last lats, the first lons) are
			// within the pairing window of each other.
			if len(got) == 0 || len(got) > 40 {
				t.Fatalf("%d paired values", len(got))
			}
			if i == 0 || d < fastest {
				fastest = d
			}
		}
		return fastest
	}
	small, large := best(input(10000)), best(input(40000))
	if ratio := float64(large) / float64(small); ratio > 8 {
		t.Fatalf("4x the keys took %.1fx as long (%v vs %v): pairing is not linear", ratio, large, small)
	}
}

// TestGeo_LosesToNERSpans replays how GLiNER labels coordinates: often each
// number of the pair as its own LOCATION, or the pair with a bracket in
// front. The pair must never beat one of those spans, and keeps only the
// bytes no GLiNER span covers.
func TestGeo_LosesToNERSpans(t *testing.T) {
	const text = "Standort: [48.7731, 9.1829] laut Protokoll"
	ps := strings.Index(text, "48.7731")
	pair := analyzer.RecognizerResult{Start: ps, End: ps + len("48.7731, 9.1829"), Score: genGeoScore, EntityType: "GEO_COORDINATES", RecognizerName: "GeoCoordinatesRecognizer"}
	lat := analyzer.RecognizerResult{Start: ps, End: ps + 7, Score: 0.41, EntityType: "LOCATION", RecognizerName: "GLiNERRecognizer"}
	lon := analyzer.RecognizerResult{Start: ps + 9, End: pair.End, Score: 0.60, EntityType: "LOCATION", RecognizerName: "GLiNERRecognizer"}
	bracket := analyzer.RecognizerResult{Start: ps - 1, End: pair.End, Score: 0.41, EntityType: "LOCATION", RecognizerName: "GLiNERRecognizer"}
	// An ORGANIZATION span through GLiNER's 0.30 per-class floor.
	org := analyzer.RecognizerResult{Start: 0, End: ps + 7, Score: 0.31, EntityType: "ORGANIZATION", RecognizerName: "GLiNERRecognizer"}
	rest := func(s, e int) analyzer.RecognizerResult { p := pair; p.Start, p.End = s, e; return p }
	for _, c := range []struct{ ner, want []analyzer.RecognizerResult }{
		{[]analyzer.RecognizerResult{lat, lon}, []analyzer.RecognizerResult{lat, rest(lat.End, lon.Start), lon}},
		{[]analyzer.RecognizerResult{bracket}, []analyzer.RecognizerResult{bracket}},
		{[]analyzer.RecognizerResult{org}, []analyzer.RecognizerResult{org, rest(org.End, pair.End)}},
	} {
		got := analyzer.RemoveConflicts(append([]analyzer.RecognizerResult{pair}, c.ner...))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("NER %+v: kept %+v, want %+v", c.ner, got, c.want)
		}
	}
}

func TestGeo_EmptyAndDigitFree(t *testing.T) {
	for _, text := range []string{"", "no digits here at all, latitude longitude"} {
		if got := genTestGeoSpans(t, text); len(got) != 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
}

// TestGeo_ReviewCases are notations the first version missed.
func TestGeo_ReviewCases(t *testing.T) {
	genTestGeoExpect(t, map[string][]string{
		// "um" and "Ms" are prose, not units.
		"Termin am Standort 48.1372, 11.5756 um 10.30 Uhr": {"48.1372, 11.5756"},
		"Location: 48.1372, 11.5756 Ms Jones":              {"48.1372, 11.5756"},
		// A float64 printed in full.
		`{"lat": 51.50512695312501, "lng": -0.09124755859375}`: {"51.50512695312501", "-0.09124755859375"},
		"Coordinates: 52.52000800000001, 13.404954000000001":   {"52.52000800000001, 13.404954000000001"},
		"N 52.52000800000001, E 13.404954000000001":            {"52.52000800000001, E 13.404954000000001"},
		"geo:52.52000800000001,13.404954000000001":             {"geo:52.52000800000001,13.404954000000001"},
		// "long" keys, and blanks instead of ":" or "=".
		`{"lat": 48.137154, "long": 11.576124}`: {"48.137154", "11.576124"},
		"lat 52.5200 lon 13.4050":               {"52.5200", "13.4050"},
		"long 1.0850 short 1.0849":              nil,
		"lat52.5200 lon13.4050":                 nil,
		// A track inherits the first pair's cue.
		`{"type":"LineString","coordinates":[[13.4050,52.5200],[13.4060,52.5210],[13.4070,52.5220],[13.4080,52.5230]]}`: {
			"13.4050,52.5200", "13.4060,52.5210", "13.4070,52.5220", "13.4080,52.5230"},
		"GPS track: 52.5200, 13.4050; 52.5210, 13.4060; 52.5220, 13.4070; 52.5230, 13.4080; 52.5240, 13.4090": {
			"52.5200, 13.4050", "52.5210, 13.4060", "52.5220, 13.4070", "52.5230, 13.4080", "52.5240, 13.4090"},
		"GPS: 52.5200, 13.4050 and much later in this long invoice the totals 12.3456, 45.6789": {"52.5200, 13.4050"},
		// A spaced degree mark after the longitude.
		"N 48.85 °, E 2.35 °":     {"48.85 °, E 2.35 °"},
		"N 48.8566 °, E 2.3522 °": {"48.8566 °, E 2.3522 °"},
	})
}
