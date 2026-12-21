package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// GeoCoordinatesRecognizer finds latitude/longitude pairs and emits entity
// "GEO_COORDINATES" (Presidio's entity name).
//
// Sources for the notations:
//
//   - ISO 6709:2022, "Standard representation of geographic point location
//     by coordinates": latitude before longitude; decimal degrees; degrees,
//     minutes and seconds (minutes and seconds below 60); N/S and E/W
//     hemisphere designators.
//   - RFC 5870, "A Uniform Resource Identifier for Geographic Locations
//     ('geo' URI)", §3.3 ABNF: geo:<lat>,<lon>[,<alt>] with optional
//     ;crs= / ;u= / other parameters, WGS 84 by default.
//   - WGS 84 ranges: latitude within ±90, longitude within ±180.
//
// Reference for scope and edge cases: Presidio
// presidio-analyzer/presidio_analyzer/predefined_recognizers/generic/geo_coordinates_recognizer.py
// (MIT). This is an independent implementation; no regex or vector is
// copied from it. Presidio ships its version disabled by default, because
// its bare-decimal-pair pattern fires with no evidence beyond the numbers.
//
// Five notations. The first one needs a context word, the rest carry their
// own evidence:
//
//  1. Bare decimal pair, "52.520008, 13.404954". Both numbers need at least
//     four fractional digits (about 11 m), and a coordinate word (latitude,
//     GPS, Koordinaten, coordonnées, …) must sit within genGeoContextWindow
//     bytes. This is a hard gate, not a score boost: a pair of floats with
//     no such word is never reported. Pairs with both values below 1 in
//     magnitude (scores, probabilities, the ocean near 0,0) and pairs that
//     are part of a longer list of high-precision floats (vectors) are
//     rejected too.
//  2. Decimal degrees with hemisphere letters, suffix or prefix:
//     "40.4461° N, 79.9822° W", "N 52.5200 E 13.4050". At least two
//     fractional digits. A decimal comma is accepted here ("52,5200° N,
//     13,4050° O"), because the hemisphere letters keep it unambiguous.
//  3. Degrees and minutes, with optional seconds, and hemisphere letters,
//     suffix or prefix: 40°26'46"N 79°58'56"W, N 52° 31.200 E 013° 24.300
//     (the geocaching format, which omits the minute mark).
//  4. geo URI (RFC 5870): geo:52.520008,13.404954;u=35.
//  5. Keyed values in logs and code: lat=48.137154 lng=11.576124,
//     "latitude": 48.1, "longitude": 11.5. Only reported when a latitude
//     key and a longitude key both appear within genGeoKeyPairWindow bytes,
//     each value with at least two fractional digits. One finding per
//     value; the keys are not redacted.
//
// Hemisphere letters are uppercase only. Longitude accepts E, W and O (Ost
// in German is east; Oeste/Ouest/Ovest in Spanish/French/Italian is west;
// either way it is a longitude). Every match is range checked: latitude
// ≤ 90 and longitude ≤ 180, 90 and 180 only with zero minutes, seconds and
// fraction, minutes and seconds below 60, and the 0,0 placeholder ("null
// island") is rejected.
//
// Not detected: ISO 6709 compact strings (+40.20361-075.00417/), NMEA
// sentences, a single unkeyed coordinate, integer-degree hemisphere pairs
// ("52° N, 13° E"), and numeric JSON values when the content is parsed as
// JSON (the JSON path analyzes string leaves only, so it never sees them).
//
// Default enablement: on, all languages. Presidio keeps its version off
// because its bare pairs are ungated; here they need a coordinate word, and
// the other notations are distinctive. On the 25,000 ai4privacy documents
// (EN/DE/ES/FR/IT) every finding was a real coordinate pair, and about
// 14 MB of model-training logs, JSONL score dumps and a CSV table gave none.

// genGeoScore is the fixed score of every geo finding.
//
// No context words are registered for the engine's boost, so the score never
// moves; the bare-pair context words are a hard gate inside this recognizer.
// Overlap reasoning (RemoveConflicts keeps the higher score and drops the
// loser whole):
//
//   - It must not outscore a wider span that contains a coordinate, or the
//     rest of that span would be left in clear text: URLRecognizer (0.6, a
//     maps link with ?q=lat,lon) and a GLiNER LOCATION span (the shipped
//     per-class threshold is 0.55, so a NER LOCATION finding scores at least
//     0.55; on a tie the earlier or longer span is kept).
//   - It should not lose to a sub-span inside the pair, or the other
//     coordinate would be left in clear text: USZipRecognizer emits
//     POSTAL_CODE (0.55) on a five-digit decimal fraction such as the
//     "72652" in "8.72652". At 0.55 the pair, which starts earlier, keeps
//     the tie.
const genGeoScore = 0.55

const (
	// genGeoContextWindow is how far (bytes, each side) the bare-pair gate
	// looks for a coordinate word.
	genGeoContextWindow = 48
	// genGeoKeyPairWindow is the largest distance (bytes) between the start
	// of a latitude key match and the start of a longitude key match.
	genGeoKeyPairWindow = 80
	// genGeoVectorLookback bounds the look-back for a preceding float, so
	// the vector check stays linear in the input.
	genGeoVectorLookback = 32
)

// genGeoContextCues gate the bare decimal pair. Lower-case; matched as whole
// words (hasLocalContextCue). Coordinate vocabulary only: generic words such
// as "position" or "long" are left out because they precede float pairs in
// finance and ML text.
var genGeoContextCues = []string{
	// English
	"latitude", "longitude", "lat", "lon", "lng", "lat/long", "lat/lon", "lat/lng", "latlng", "latlon",
	"coordinate", "coordinates", "coords", "gps", "geo", "geolocation", "geotag", "geocode", "waypoint",
	"location", "located",
	// German
	"koordinate", "koordinaten", "geokoordinaten", "breitengrad", "längengrad", "standort", "ort",
	// French
	"coordonnée", "coordonnées", "coordonnees", "emplacement", "localisation",
	// Spanish / Portuguese
	"coordenada", "coordenadas", "latitud", "longitud", "ubicación", "ubicacion", "localização", "localizacao",
	// Italian
	"coordinata", "latitudine", "longitudine",
	// Dutch
	"coördinaten", "coordinaten", "breedtegraad", "lengtegraad", "locatie",
}

// Regex building blocks. Whitespace between parts is short, bounded and
// single-line, so a pair never spans two lines of a table.
const (
	genGeoWS        = `[ \t]{0,3}`
	genGeoDegMark   = `(?:°|º|˚)`
	genGeoMinMark   = `(?:'|′|’|´)`
	genGeoSecMark   = `(?:"|″|”|''|′′|’’)`
	genGeoSign      = `([+\-−]?)`
	genGeoPairSep   = `[,;/]?`
	genGeoMinSecNum = `(\d{1,2}(?:[.,]\d{1,6})?)`
)

// genGeoDMSPart matches one degrees-minutes[-seconds] value: degrees and a
// degree mark, minutes, then optionally a minute mark followed optionally by
// seconds and a second mark. Seconds require the minute mark. Three groups:
// degrees, minutes, seconds (may be empty).
const genGeoDMSPart = `(\d{1,3})` + genGeoWS + genGeoDegMark + genGeoWS + genGeoMinSecNum +
	`(?:` + genGeoWS + genGeoMinMark + `(?:` + genGeoWS + genGeoMinSecNum + genGeoWS + genGeoSecMark + `)?)?`

var (
	// Notation 1. Groups: latSign, latInt, latFrac, lonSign, lonInt, lonFrac.
	genGeoBarePairRE = regexp.MustCompile(
		genGeoSign + `(\d{1,3})\.(\d{4,10})` + genGeoDegMark + `?` + genGeoWS + `,` + genGeoWS +
			genGeoSign + `(\d{1,3})\.(\d{4,10})` + genGeoDegMark + `?`)

	// Notation 2, hemisphere after the number. Groups: latInt, latFrac,
	// latHemi, lonInt, lonFrac, lonHemi.
	genGeoDecHemiSuffixRE = regexp.MustCompile(
		`(\d{1,2})[.,](\d{2,10})` + genGeoWS + genGeoDegMark + `?` + genGeoWS + `([NS])` + genGeoWS + genGeoPairSep + genGeoWS +
			`(\d{1,3})[.,](\d{2,10})` + genGeoWS + genGeoDegMark + `?` + genGeoWS + `([EWO])`)

	// Notation 2, hemisphere before the number. Groups: latHemi, latInt,
	// latFrac, lonHemi, lonInt, lonFrac.
	genGeoDecHemiPrefixRE = regexp.MustCompile(
		`([NS])` + genGeoWS + `(\d{1,2})[.,](\d{2,10})` + genGeoWS + genGeoDegMark + `?` + genGeoWS + genGeoPairSep + genGeoWS +
			`([EWO])` + genGeoWS + `(\d{1,3})[.,](\d{2,10})` + genGeoDegMark + `?`)

	// Notation 3, hemisphere after. Groups: latDeg, latMin, latSec, latHemi,
	// lonDeg, lonMin, lonSec, lonHemi.
	genGeoDMSSuffixRE = regexp.MustCompile(
		genGeoDMSPart + genGeoWS + `([NS])` + genGeoWS + genGeoPairSep + genGeoWS + genGeoDMSPart + genGeoWS + `([EWO])`)

	// Notation 3, hemisphere before. Groups: latHemi, latDeg, latMin, latSec,
	// lonHemi, lonDeg, lonMin, lonSec.
	genGeoDMSPrefixRE = regexp.MustCompile(
		`([NS])` + genGeoWS + genGeoDMSPart + genGeoWS + genGeoPairSep + genGeoWS + `([EWO])` + genGeoWS + genGeoDMSPart)

	// Notation 4, RFC 5870 §3.3: "geo:" coordinates *parameter, where
	// coordinates = num "," num [ "," num ], num = [ "-" ] 1*DIGIT [ "." 1*DIGIT ],
	// and a parameter is ";" pname [ "=" pvalue ]. The scheme is
	// case-insensitive (RFC 3986 §3.1). Groups: lat, lon.
	genGeoURIRE = regexp.MustCompile(
		`(?i)geo:(-?\d{1,3}(?:\.\d{1,15})?),(-?\d{1,3}(?:\.\d{1,15})?)(?:,-?\d{1,6}(?:\.\d{1,15})?)?` +
			`(?:;[A-Za-z0-9-]+(?:=[A-Za-z0-9\-._~\[\]:&+$%!]+)?)*`)

	// Notation 5. Groups: key, value. The character before the key is
	// checked in code: a key may follow a prefix joined by "_", "-" or "."
	// (gps_lat, location.lng), but not a letter (flat, plateau).
	genGeoKeyedRE = regexp.MustCompile(
		`(?i)(latitude|longitude|lat|lng|lon)["']?` + genGeoWS + `[:=]` + genGeoWS + `["']?` +
			`([+\-−]?\d{1,3}\.\d{2,10})`)

	// genGeoFourDecimalsRE is a cheap prefilter for notation 1 (it has a
	// literal prefix, so the regexp package scans for "." with IndexByte).
	genGeoFourDecimalsRE = regexp.MustCompile(`\.\d{4}`)

	// genGeoTrailingFloatRE / genGeoLeadingFloatRE spot a bare pair that is
	// part of a longer list of high-precision floats (a vector).
	genGeoTrailingFloatRE = regexp.MustCompile(`^` + genGeoWS + `,` + genGeoWS + `[+\-−]?\d{1,3}\.\d{4,}`)
	genGeoLeadingFloatRE  = regexp.MustCompile(`\d\.\d{4,}` + genGeoDegMark + `?` + genGeoWS + `,` + genGeoWS + `$`)
)

// genGeoRecognizer implements analyzer.EntityRecognizer for GEO_COORDINATES.
type genGeoRecognizer struct{}

// NewGeoCoordinatesRecognizer detects geographic coordinates in the notations
// listed above, for all languages.
func NewGeoCoordinatesRecognizer() *genGeoRecognizer { return &genGeoRecognizer{} }

func (r *genGeoRecognizer) Name() string                 { return "GeoCoordinatesRecognizer" }
func (r *genGeoRecognizer) SupportedEntities() []string  { return []string{"GEO_COORDINATES"} }
func (r *genGeoRecognizer) SupportedLanguages() []string { return []string{"*"} }

type genGeoSpan struct{ s, e int }

func (r *genGeoRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	if text == "" || !strings.ContainsAny(text, "0123456789") {
		return nil, nil
	}
	var spans []genGeoSpan
	spans = append(spans, genGeoBarePairs(text)...)
	spans = append(spans, genGeoDecHemi(text)...)
	spans = append(spans, genGeoDMS(text)...)
	spans = append(spans, genGeoURIs(text)...)
	spans = append(spans, genGeoKeyed(text)...)
	spans = genGeoMergeSpans(spans)

	out := make([]analyzer.RecognizerResult, 0, len(spans))
	for _, sp := range spans {
		out = append(out, analyzer.RecognizerResult{
			Start:          sp.s,
			End:            sp.e,
			Score:          genGeoScore,
			EntityType:     "GEO_COORDINATES",
			RecognizerName: "GeoCoordinatesRecognizer",
		})
	}
	return out, nil
}

// genGeoBarePairs finds notation 1.
func genGeoBarePairs(text string) []genGeoSpan {
	if !genGeoFourDecimalsRE.MatchString(text) {
		return nil
	}
	var out []genGeoSpan
	for _, m := range genGeoBarePairRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genGeoIsNumberGlue(text[s-1]) {
			continue
		}
		if genGeoNumberContinues(text, e) {
			continue
		}
		lat, ok1 := genGeoDecimal(text, m[2], m[3], m[4], m[5], m[6], m[7])
		lon, ok2 := genGeoDecimal(text, m[8], m[9], m[10], m[11], m[12], m[13])
		if !ok1 || !ok2 || !genGeoInRange(lat, lon, text[m[6]:m[7]], text[m[12]:m[13]]) {
			continue
		}
		if genGeoAbs(lat) < 1 && genGeoAbs(lon) < 1 {
			continue
		}
		if genGeoTrailingFloatRE.MatchString(text[e:]) || genGeoLeadingFloatRE.MatchString(text[max(0, s-genGeoVectorLookback):s]) {
			continue
		}
		if !hasLocalContextCue(text, s, e, genGeoContextWindow, genGeoContextWindow, genGeoContextCues) {
			continue
		}
		out = append(out, genGeoSpan{s, e})
	}
	return out
}

// genGeoDecHemi finds notation 2 (suffix and prefix forms).
func genGeoDecHemi(text string) []genGeoSpan {
	var out []genGeoSpan
	for _, m := range genGeoDecHemiSuffixRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genGeoIsNumberGlue(text[s-1]) {
			continue
		}
		if e < len(text) && genIsASCIIAlnum(text[e]) {
			continue
		}
		lat, ok1 := genGeoDecimal(text, -1, -1, m[2], m[3], m[4], m[5])
		lon, ok2 := genGeoDecimal(text, -1, -1, m[8], m[9], m[10], m[11])
		if ok1 && ok2 && genGeoInRange(lat, lon, text[m[4]:m[5]], text[m[10]:m[11]]) {
			out = append(out, genGeoSpan{s, e})
		}
	}
	for _, m := range genGeoDecHemiPrefixRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genIsWordByte(text[s-1]) {
			continue
		}
		if genGeoNumberContinues(text, e) {
			continue
		}
		lat, ok1 := genGeoDecimal(text, -1, -1, m[4], m[5], m[6], m[7])
		lon, ok2 := genGeoDecimal(text, -1, -1, m[10], m[11], m[12], m[13])
		if ok1 && ok2 && genGeoInRange(lat, lon, text[m[6]:m[7]], text[m[12]:m[13]]) {
			out = append(out, genGeoSpan{s, e})
		}
	}
	return out
}

// genGeoDMS finds notation 3 (suffix and prefix forms).
func genGeoDMS(text string) []genGeoSpan {
	if !strings.ContainsAny(text, "°º˚") {
		return nil
	}
	var out []genGeoSpan
	for _, m := range genGeoDMSSuffixRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genGeoIsNumberGlue(text[s-1]) {
			continue
		}
		if e < len(text) && genIsASCIIAlnum(text[e]) {
			continue
		}
		if genGeoValidDMS(text, m[2:8], m[10:16]) {
			out = append(out, genGeoSpan{s, e})
		}
	}
	for _, m := range genGeoDMSPrefixRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genIsWordByte(text[s-1]) {
			continue
		}
		if genGeoNumberContinues(text, e) {
			continue
		}
		if genGeoValidDMS(text, m[4:10], m[12:18]) {
			out = append(out, genGeoSpan{s, e})
		}
	}
	return out
}

// genGeoURIs finds notation 4.
func genGeoURIs(text string) []genGeoSpan {
	var out []genGeoSpan
	for _, m := range genGeoURIRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genIsWordByte(text[s-1]) {
			continue
		}
		// A sentence-final "." or ":" is punctuation, not a parameter value.
		for e > s && (text[e-1] == '.' || text[e-1] == ':') {
			e--
		}
		if e < len(text) && (genIsASCIIAlnum(text[e]) || (text[e] == '.' && e+1 < len(text) && text[e+1] >= '0' && text[e+1] <= '9')) {
			continue
		}
		lat, err1 := strconv.ParseFloat(text[m[2]:m[3]], 64)
		lon, err2 := strconv.ParseFloat(text[m[4]:m[5]], 64)
		if err1 != nil || err2 != nil || !genGeoInRange(lat, lon, genGeoFracOf(text[m[2]:m[3]]), genGeoFracOf(text[m[4]:m[5]])) {
			continue
		}
		out = append(out, genGeoSpan{s, e})
	}
	return out
}

// genGeoKeyed finds notation 5: a latitude-keyed and a longitude-keyed value
// close to each other. Each value is its own span.
func genGeoKeyed(text string) []genGeoSpan {
	type kv struct {
		keyStart int
		isLat    bool
		val      float64
		vs, ve   int
	}
	if !genGeoContainsFoldASCII(text, "lat") || !(genGeoContainsFoldASCII(text, "lon") || genGeoContainsFoldASCII(text, "lng")) {
		return nil
	}
	var lats, lons []kv
	for _, m := range genGeoKeyedRE.FindAllStringSubmatchIndex(text, -1) {
		s := m[0]
		if s > 0 && genIsASCIIAlnum(text[s-1]) {
			continue // flat=, plateau:, but gps_lat= and location.lng: pass
		}
		vs, ve := m[4], m[5]
		if genGeoNumberContinues(text, ve) {
			continue
		}
		v, err := strconv.ParseFloat(strings.Replace(text[vs:ve], "−", "-", 1), 64)
		if err != nil {
			continue
		}
		key := strings.ToLower(text[m[2]:m[3]])
		isLat := key == "lat" || key == "latitude"
		if isLat && genGeoAbs(v) > 90 || !isLat && genGeoAbs(v) > 180 {
			continue
		}
		e := kv{keyStart: s, isLat: isLat, val: v, vs: vs, ve: ve}
		if isLat {
			lats = append(lats, e)
		} else {
			lons = append(lons, e)
		}
	}
	if len(lats) == 0 || len(lons) == 0 {
		return nil
	}
	near := func(a, b kv) bool {
		d := a.keyStart - b.keyStart
		if d < 0 {
			d = -d
		}
		return d <= genGeoKeyPairWindow && !(a.val == 0 && b.val == 0)
	}
	var out []genGeoSpan
	for _, la := range lats {
		for _, lo := range lons {
			if near(la, lo) {
				out = append(out, genGeoSpan{la.vs, la.ve})
				break
			}
		}
	}
	for _, lo := range lons {
		for _, la := range lats {
			if near(la, lo) {
				out = append(out, genGeoSpan{lo.vs, lo.ve})
				break
			}
		}
	}
	return out
}

// genGeoValidDMS range-checks a degrees/minutes/seconds pair. lat and lon are
// the submatch index slices (start, end) for degrees, minutes and seconds.
func genGeoValidDMS(text string, lat, lon []int) bool {
	ld, lm, ls, ok1 := genGeoDMSValues(text, lat)
	od, om, os, ok2 := genGeoDMSValues(text, lon)
	if !ok1 || !ok2 {
		return false
	}
	if ld > 90 || od > 180 || lm >= 60 || om >= 60 || ls >= 60 || os >= 60 {
		return false
	}
	if ld == 90 && (lm != 0 || ls != 0) || od == 180 && (om != 0 || os != 0) {
		return false
	}
	return ld+lm+ls+od+om+os != 0
}

func genGeoDMSValues(text string, idx []int) (deg, mins, secs float64, ok bool) {
	parse := func(i int) (float64, bool) {
		if idx[i] < 0 {
			return 0, true
		}
		v, err := strconv.ParseFloat(strings.Replace(text[idx[i]:idx[i+1]], ",", ".", 1), 64)
		return v, err == nil
	}
	var ok1, ok2, ok3 bool
	deg, ok1 = parse(0)
	mins, ok2 = parse(2)
	secs, ok3 = parse(4)
	return deg, mins, secs, ok1 && ok2 && ok3
}

// genGeoDecimal assembles a signed decimal from submatch indices. Pass -1 for
// the sign indices when the notation has no sign.
func genGeoDecimal(text string, signS, signE, intS, intE, fracS, fracE int) (float64, bool) {
	if intS < 0 || fracS < 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(text[intS:intE]+"."+text[fracS:fracE], 64)
	if err != nil {
		return 0, false
	}
	if signS >= 0 && signE > signS && text[signS:signE] != "+" {
		v = -v
	}
	return v, true
}

// genGeoInRange checks WGS 84 ranges. 90 and 180 are allowed only with a zero
// fraction; latFrac / lonFrac are the fractional digit strings ("" if none).
// The 0,0 placeholder is rejected.
func genGeoInRange(lat, lon float64, latFrac, lonFrac string) bool {
	al, ao := genGeoAbs(lat), genGeoAbs(lon)
	if al > 90 || ao > 180 {
		return false
	}
	if al == 90 && strings.Trim(latFrac, "0") != "" || ao == 180 && strings.Trim(lonFrac, "0") != "" {
		return false
	}
	return !(lat == 0 && lon == 0)
}

func genGeoFracOf(num string) string {
	if i := strings.IndexByte(num, '.'); i >= 0 {
		return num[i+1:]
	}
	return ""
}

func genGeoAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// genGeoIsNumberGlue reports whether b, just before a match, means the match
// starts mid-token: a letter, digit, underscore or a decimal point.
func genGeoIsNumberGlue(b byte) bool {
	return genIsWordByte(b) || b == '.'
}

// genGeoNumberContinues reports whether the text at e continues the number
// or word the match ended in: a letter, digit or underscore, or a "." that
// is followed by a digit (13.4050.1 is not a coordinate).
func genGeoNumberContinues(text string, e int) bool {
	if e >= len(text) {
		return false
	}
	if genIsWordByte(text[e]) {
		return true
	}
	return text[e] == '.' && e+1 < len(text) && text[e+1] >= '0' && text[e+1] <= '9'
}

// genGeoContainsFoldASCII reports whether text contains needle (lower-case
// ASCII) under ASCII case folding, without allocating a lowered copy.
func genGeoContainsFoldASCII(text, needle string) bool {
	n := len(needle)
	for i := 0; i+n <= len(text); i++ {
		j := 0
		for ; j < n; j++ {
			c := text[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

// genIsWordByte reports whether b is an ASCII letter, digit or underscore.
func genIsWordByte(b byte) bool {
	return genIsASCIIAlnum(b) || b == '_'
}

// genGeoMergeSpans sorts spans and merges overlapping ones into their union,
// so two notations matching the same coordinates give one finding.
func genGeoMergeSpans(spans []genGeoSpan) []genGeoSpan {
	if len(spans) < 2 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].s != spans[j].s {
			return spans[i].s < spans[j].s
		}
		return spans[i].e > spans[j].e
	})
	out := spans[:1]
	for _, sp := range spans[1:] {
		last := &out[len(out)-1]
		if sp.s < last.e {
			if sp.e > last.e {
				last.e = sp.e
			}
			continue
		}
		out = append(out, sp)
	}
	return out
}
