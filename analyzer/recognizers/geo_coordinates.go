package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// GeoCoordinatesRecognizer finds latitude/longitude pairs as GEO_COORDINATES
// (Presidio's entity name; scope follows geo_coordinates_recognizer.py, MIT).
//
// Notations: bare decimal pair (gated on a nearby coordinate word), decimal
// degrees and DMS with hemisphere letters (ISO 6709), keyed lat/lng values, and
// geo URIs (RFC 5870). Every match is range checked and 0,0 is rejected.
// Hemisphere letters are uppercase only (E, W, O). Not detected: compact ISO
// 6709, NMEA, single unkeyed values, integer-degree pairs.

// genGeoScore is the fixed score of every geo finding: 0.30, the server's
// default threshold (see genUUIDScore).
//
// RemoveConflicts never lets a geo finding displace an overlapping one, so
// GLiNER LOCATION spans keep their type (TestGeo_LosesToNERSpans). A
// higher-scoring pattern sub-span takes its own bytes and geo covers the rest.
const genGeoScore = 0.30

const (
	// Bytes, each side, searched for a coordinate word.
	genGeoContextWindow = 48
	// Largest distance between a latitude key start and a longitude key start.
	genGeoKeyPairWindow = 80
	// Bounds the preceding-float look-back so the vector check stays linear.
	genGeoVectorLookback = 32
)

// genGeoContextCues gate the bare decimal pair (lower-case, whole words).
// Generic words like "position" or "long" are left out: they precede float
// pairs in finance and ML text.
var genGeoContextCues = []string{
	"latitude", "longitude", "lat/long", "lat/lon", "lat/lng", "latlng", "latlon",
	"coordinate", "coordinates", "coords", "gps", "geo", "geolocation", "geotag", "geocode", "waypoint",
	"location", "located",
	"koordinate", "koordinaten", "geokoordinaten", "breitengrad", "längengrad", "standort", "ort",
	"coordonnée", "coordonnées", "coordonnees", "emplacement", "localisation",
	"coordenada", "coordenadas", "latitud", "longitud", "ubicación", "ubicacion", "localização", "localizacao",
	"coordinata", "latitudine", "longitudine",
	"coördinaten", "coordinaten", "breedtegraad", "lengtegraad", "locatie",
}

// Abbreviations are ambiguous alone (LON is London, lat. is lateral), so the
// gate needs one of each.
var (
	genGeoShortLatCues = []string{"lat"}
	genGeoShortLonCues = []string{"lon", "lng"}
)

// genGeoUnitWords are units and currencies that mark a pair as measurements or prices.
var genGeoUnitWords = map[string]bool{
	"mm": true, "cm": true, "km": true, "nm": true,
	"mg": true, "kg": true, "ml": true, "kn": true, "kw": true, "mw": true, "kwh": true, "mwh": true,
	"hz": true, "khz": true, "mhz": true, "ghz": true, "px": true, "pt": true, "pts": true,
	"eur": true, "usd": true, "gbp": true, "chf": true, "jpy": true, "cny": true,
}

// Whitespace is bounded and single-line so a pair never spans table lines.
const (
	genGeoWS        = `[ \t]{0,3}`
	genGeoDegMark   = `(?:°|º|˚)`
	genGeoMinMark   = `(?:'|′|’|´)`
	genGeoSecMark   = `(?:"|″|”|''|′′|’’)`
	genGeoSign      = `([+\-−]?)`
	genGeoPairSep   = `[,;/]?`
	genGeoMinSecNum = `(\d{1,2}(?:[.,]\d{1,6})?)`
	// A float64 printed in full has 17 significant digits, plus leading zeros
	// for a small value.
	genGeoFrac4 = `(\d{4,20})`
	genGeoFrac2 = `(\d{2,20})`
)

// genGeoDMSPart matches one degrees-minutes[-seconds] value. Groups: degrees,
// minutes, seconds (may be empty).
const genGeoDMSPart = `(\d{1,3})` + genGeoWS + genGeoDegMark + genGeoWS + genGeoMinSecNum +
	`(?:` + genGeoWS + genGeoMinMark + `(?:` + genGeoWS + genGeoMinSecNum + genGeoWS + genGeoSecMark + `)?)?`

var (
	// Notation 1. Groups: latSign, latInt, latFrac, lonSign, lonInt, lonFrac.
	genGeoBarePairRE = regexp.MustCompile(
		genGeoSign + `(\d{1,3})\.` + genGeoFrac4 + genGeoDegMark + `?` + genGeoWS + `,` + genGeoWS +
			genGeoSign + `(\d{1,3})\.` + genGeoFrac4 + genGeoDegMark + `?`)

	// Notation 2, hemisphere after the number. Groups: latInt, latFrac,
	// latHemi, lonInt, lonFrac, lonHemi.
	genGeoDecHemiSuffixRE = regexp.MustCompile(
		`(\d{1,2})[.,]` + genGeoFrac2 + genGeoWS + genGeoDegMark + `?` + genGeoWS + `([NS])` + genGeoWS + genGeoPairSep + genGeoWS +
			`(\d{1,3})[.,]` + genGeoFrac2 + genGeoWS + genGeoDegMark + `?` + genGeoWS + `([EWO])`)

	// Notation 2, hemisphere before the number. Groups: latHemi, latInt,
	// latFrac, lonHemi, lonInt, lonFrac.
	genGeoDecHemiPrefixRE = regexp.MustCompile(
		`([NS])` + genGeoWS + `(\d{1,2})[.,]` + genGeoFrac2 + genGeoWS + genGeoDegMark + `?` + genGeoWS + genGeoPairSep + genGeoWS +
			`([EWO])` + genGeoWS + `(\d{1,3})[.,]` + genGeoFrac2 + `(?:` + genGeoWS + genGeoDegMark + `)?`)

	// Notation 3, hemisphere after. Groups: latDeg, latMin, latSec, latHemi,
	// lonDeg, lonMin, lonSec, lonHemi.
	genGeoDMSSuffixRE = regexp.MustCompile(
		genGeoDMSPart + genGeoWS + `([NS])` + genGeoWS + genGeoPairSep + genGeoWS + genGeoDMSPart + genGeoWS + `([EWO])`)

	// Notation 3, hemisphere before. Groups: latHemi, latDeg, latMin, latSec,
	// lonHemi, lonDeg, lonMin, lonSec.
	genGeoDMSPrefixRE = regexp.MustCompile(
		`([NS])` + genGeoWS + genGeoDMSPart + genGeoWS + genGeoPairSep + genGeoWS + `([EWO])` + genGeoWS + genGeoDMSPart)

	// Notation 4, RFC 5870 §3.3; the scheme is case-insensitive (RFC 3986
	// §3.1). Groups: lat, lon.
	genGeoURIRE = regexp.MustCompile(
		`(?i)geo:(-?\d{1,3}(?:\.\d{1,20})?),(-?\d{1,3}(?:\.\d{1,20})?)(?:,-?\d{1,6}(?:\.\d{1,20})?)?` +
			`(?:;[A-Za-z0-9-]+(?:=[A-Za-z0-9\-._~\[\]:&+$%!]+)?)*`)

	// Notation 5. Groups: key, value. A key may follow "_", "-" or "." but not
	// a letter (flat, plateau); checked in code. The value follows ":", "=" or
	// blanks ("lat 52.52 lon 13.40").
	genGeoKeyedRE = regexp.MustCompile(
		`(?i)(latitude|longitude|long|lat|lng|lon)["']?` + genGeoWS + `[:=]?` + genGeoWS + `["']?` +
			`([+\-−]?\d{1,3}\.\d{2,20})`)

	// Cheap prefilter for notation 1.
	genGeoFourDecimalsRE = regexp.MustCompile(`\.\d{4}`)

	// Spot a bare pair that is part of a longer float list (a vector).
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
	prevEnd := -1
	for _, m := range genGeoBarePairRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[0], m[1]
		if s > 0 && genGeoIsNumberGlue(text[s-1]) {
			continue
		}
		if genGeoNumberContinues(text, e) {
			continue
		}
		a, ok1 := genGeoDecimal(text, m[2], m[3], m[4], m[5], m[6], m[7])
		b, ok2 := genGeoDecimal(text, m[8], m[9], m[10], m[11], m[12], m[13])
		fa, fb := text[m[6]:m[7]], text[m[12]:m[13]]
		// Latitude first (ISO 6709). Inside a JSON array the order can also
		// be longitude first (a GeoJSON position).
		if !ok1 || !ok2 || !(genGeoInRange(a, b, fa, fb) || genGeoOpensArray(text, s) && genGeoInRange(b, a, fb, fa)) {
			continue
		}
		if genGeoAbs(a) < 1 && genGeoAbs(b) < 1 {
			continue
		}
		if genGeoTrailingFloatRE.MatchString(text[e:]) || genGeoLeadingFloatRE.MatchString(text[max(0, s-genGeoVectorLookback):s]) {
			continue
		}
		if genGeoFollowedByUnit(text, e) || genGeoZeroPadded(text, m[4], m[5]) || genGeoZeroPadded(text, m[10], m[11]) {
			continue
		}
		if !genGeoHasCue(text, s, e) && !genGeoNextInRun(text, prevEnd, s) {
			continue
		}
		out = append(out, genGeoSpan{s, e})
		prevEnd = e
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
		// Groups 2 and 5 are the fractions; the degree mark, if any, sits
		// between a fraction and the hemisphere letter after it.
		if !genGeoHemiPrecisionOK(text[m[4]:m[5]], text[m[5]:m[6]]) || !genGeoHemiPrecisionOK(text[m[10]:m[11]], text[m[11]:m[12]]) {
			continue
		}
		lat, ok1 := genGeoDecimal(text, -1, -1, m[2], m[3], m[4], m[5])
		lon, ok2 := genGeoDecimal(text, -1, -1, m[8], m[9], m[10], m[11])
		if ok1 && ok2 && genGeoInRange(lat, lon, text[m[4]:m[5]], text[m[10]:m[11]]) {
			out = append(out, genGeoSpan{s, genGeoTrimTrailingHemi(text, s, e)})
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
		// Groups 3 and 6 are the fractions; the degree mark, if any,
		// follows the fraction.
		if !genGeoHemiPrecisionOK(text[m[6]:m[7]], text[m[7]:m[8]]) || !genGeoHemiPrecisionOK(text[m[12]:m[13]], text[m[13]:e]) {
			continue
		}
		lat, ok1 := genGeoDecimal(text, -1, -1, m[4], m[5], m[6], m[7])
		lon, ok2 := genGeoDecimal(text, -1, -1, m[10], m[11], m[12], m[13])
		if ok1 && ok2 && genGeoInRange(lat, lon, text[m[6]:m[7]], text[m[12]:m[13]]) {
			out = append(out, genGeoSpan{genGeoTrimLeadingHemi(text, s, e), e})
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
			out = append(out, genGeoSpan{s, genGeoTrimTrailingHemi(text, s, e)})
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
			out = append(out, genGeoSpan{genGeoTrimLeadingHemi(text, s, e), e})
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
		if vs == m[3] {
			continue // lat52.52: no separator
		}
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
	// hasPartner reports whether an entry of others (sorted by keyStart) has
	// its key within genGeoKeyPairWindow of x's and the pair is not both below
	// 1 in magnitude. *lo only advances, which keeps pairing linear.
	hasPartner := func(x kv, others []kv, lo *int) bool {
		for *lo < len(others) && others[*lo].keyStart < x.keyStart-genGeoKeyPairWindow {
			*lo++
		}
		for k := *lo; k < len(others) && others[k].keyStart <= x.keyStart+genGeoKeyPairWindow; k++ {
			if genGeoAbs(x.val) >= 1 || genGeoAbs(others[k].val) >= 1 {
				return true
			}
		}
		return false
	}
	var out []genGeoSpan
	lo := 0
	for _, la := range lats {
		if hasPartner(la, lons, &lo) {
			out = append(out, genGeoSpan{la.vs, la.ve})
		}
	}
	lo = 0
	for _, ln := range lons {
		if hasPartner(ln, lats, &lo) {
			out = append(out, genGeoSpan{ln.vs, ln.ve})
		}
	}
	return out
}

// genGeoValidDMS range-checks a degrees/minutes/seconds pair; lat and lon are
// submatch index slices.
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

// genGeoDecimal assembles a signed decimal; pass -1 sign indices for unsigned notations.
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

// genGeoInRange checks WGS 84 ranges (90 and 180 only with a zero fraction)
// and rejects the 0,0 placeholder.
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

// genGeoIsNumberGlue reports whether b, just before a match, puts it mid-token.
func genGeoIsNumberGlue(b byte) bool {
	return genIsWordByte(b) || b == '.'
}

// genGeoNumberContinues reports whether the text at e continues the match's
// number or word (13.4050.1 is not a coordinate).
func genGeoNumberContinues(text string, e int) bool {
	if e >= len(text) {
		return false
	}
	if genIsWordByte(text[e]) {
		return true
	}
	return text[e] == '.' && e+1 < len(text) && text[e+1] >= '0' && text[e+1] <= '9'
}

// genGeoHasCue is the bare-pair gate: a coordinate word, or both a latitude and
// a longitude abbreviation, within genGeoContextWindow.
func genGeoHasCue(text string, s, e int) bool {
	w := genGeoContextWindow
	if hasLocalContextCue(text, s, e, w, w, genGeoContextCues) {
		return true
	}
	return hasLocalContextCue(text, s, e, w, w, genGeoShortLatCues) && hasLocalContextCue(text, s, e, w, w, genGeoShortLonCues)
}

// genGeoNextInRun reports whether a pair at s follows the pair found before it
// (ending at prevEnd) with only list punctuation between, so a track or a
// GeoJSON ring inherits the first pair's cue.
func genGeoNextInRun(text string, prevEnd, s int) bool {
	if prevEnd < 0 || s-prevEnd > 8 {
		return false
	}
	for i := prevEnd; i < s; i++ {
		if strings.IndexByte(" \t\r\n,;[]()", text[i]) < 0 {
			return false
		}
	}
	return true
}

// genGeoZeroPadded reports a multi-digit integer part with a leading zero ("03").
func genGeoZeroPadded(text string, s, e int) bool {
	return e-s > 1 && text[s] == '0'
}

// genGeoOpensArray reports whether a "[" precedes position s, blanks aside.
func genGeoOpensArray(text string, s int) bool {
	for s > 0 && (text[s-1] == ' ' || text[s-1] == '\t') {
		s--
	}
	return s > 0 && text[s-1] == '['
}

// genGeoFollowedByUnit reports whether a unit or currency follows e after at
// most one space ("1.2345, 1.4567 EUR", "13.4050%").
func genGeoFollowedByUnit(text string, e int) bool {
	if e < len(text) && (text[e] == ' ' || text[e] == '\t') {
		e++
	}
	if e >= len(text) {
		return false
	}
	for _, sym := range []string{"%", "€", "$", "£", "¥"} {
		if strings.HasPrefix(text[e:], sym) {
			return true
		}
	}
	end := e
	for end < len(text) && end-e < 4 && (text[end] >= 'a' && text[end] <= 'z' || text[end] >= 'A' && text[end] <= 'Z') {
		end++
	}
	if end == e || end < len(text) && genIsASCIIAlnum(text[end]) {
		return false
	}
	return genGeoUnitWords[strings.ToLower(text[e:end])]
}

// genGeoHemiPrecisionOK applies the notation 2 precision floor: four decimals
// always pass, two or three only with a degree mark in after.
func genGeoHemiPrecisionOK(frac, after string) bool {
	return len(frac) >= 4 || strings.ContainsAny(after, "°º˚")
}

// genGeoTrimTrailingHemi drops a trailing hemisphere letter and returns the new end.
func genGeoTrimTrailingHemi(text string, s, e int) int {
	if e > s && strings.IndexByte("EWO", text[e-1]) >= 0 {
		e--
		for e > s && (text[e-1] == ' ' || text[e-1] == '\t') {
			e--
		}
	}
	return e
}

// genGeoTrimLeadingHemi drops a leading hemisphere letter and returns the new start.
func genGeoTrimLeadingHemi(text string, s, e int) int {
	if s < e && (text[s] == 'N' || text[s] == 'S') {
		s++
		for s < e && (text[s] == ' ' || text[s] == '\t') {
			s++
		}
	}
	return s
}

// genGeoContainsFoldASCII reports whether text contains the lower-case ASCII
// needle, case-folded, without allocating.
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

// genGeoMergeSpans merges overlapping spans so two notations give one finding.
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
