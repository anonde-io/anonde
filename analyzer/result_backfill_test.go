package analyzer

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// Tests for the coverage rule of RemoveConflicts: a conflict's loser keeps
// every stretch no kept finding covers, so the output covers exactly the
// union of the input spans. All findings here are synthetic.

// coverSet returns the covered byte offsets of findings.
func coverSet(findings []RecognizerResult) map[int]bool {
	out := map[int]bool{}
	for _, r := range findings {
		for i := r.Start; i < r.End; i++ {
			out[i] = true
		}
	}
	return out
}

// legacyScan is the conflict scan as it was before the coverage rule: the
// same order and the same shouldReplace, comparing with the last kept
// finding only, losers dropped whole. The coverage rule must keep every
// finding this keeps, unchanged.
func legacyScan(in []RecognizerResult) []RecognizerResult {
	if len(in) == 0 {
		return nil
	}
	s := append([]RecognizerResult(nil), in...)
	SortResults(s)
	kept := []RecognizerResult{s[0]}
	for _, r := range s[1:] {
		last := kept[len(kept)-1]
		if !r.Overlaps(last) {
			kept = append(kept, r)
			continue
		}
		if shouldReplace(last, r) {
			kept[len(kept)-1] = r
		}
	}
	return kept
}

// checkNoOverlap fails if two output findings overlap.
func checkNoOverlap(t *testing.T, label string, out []RecognizerResult) {
	t.Helper()
	s := append([]RecognizerResult(nil), out...)
	sort.Slice(s, func(i, j int) bool { return s[i].Start < s[j].Start })
	for i := 1; i < len(s); i++ {
		if s[i].Start < s[i-1].End {
			t.Fatalf("%s: output findings overlap: %+v and %+v", label, s[i-1], s[i])
		}
	}
}

// checkPiecesOfInputs fails unless each output finding is a stretch of an
// input finding with the same type, score and recognizer.
func checkPiecesOfInputs(t *testing.T, label string, in, out []RecognizerResult) {
	t.Helper()
	for _, o := range out {
		ok := false
		for _, r := range in {
			if r.EntityType == o.EntityType && r.Score == o.Score && r.RecognizerName == o.RecognizerName &&
				r.Start <= o.Start && o.End <= r.End && o.Start < o.End {
				ok = true
				break
			}
		}
		if !ok {
			t.Fatalf("%s: output %+v is not a stretch of any input finding", label, o)
		}
	}
}

// propertyText builds a text of ASCII letters, digits, spaces, punctuation
// and multibyte runes (2, 3 and 4 bytes).
func propertyText(r *rand.Rand, runes int) string {
	pool := []string{"a", "Z", "7", "0", " ", " ", "-", ".", ",", "+", "(", "ä", "ẞ", "中", "１", "😀", "\u200b", "İ"}
	var b strings.Builder
	for i := 0; i < runes; i++ {
		b.WriteString(pool[r.Intn(len(pool))])
	}
	return b.String()
}

var propertyTypes = []struct{ entity, recognizer string }{
	{"PERSON", "GLiNERRecognizer"},
	{"PERSON", "DEAnomalyRecognizer"},
	{"ORGANIZATION", "GLiNERFlatNERRecognizer"},
	{"LOCATION", "GLiNERPool"},
	{"LOCATION", "DEPlaceRecognizer"},
	{"POSTAL_CODE", "DEPostalCodeRecognizer"},
	{"STREET_ADDRESS", "StreetAddressRecognizer"},
	{"PHONE_NUMBER", "PhoneRecognizer"},
	{"PHONE_NUMBER", "DEPhoneRecognizer"},
	{"UK_NHS", "UKNHSRecognizer"},
	{"AU_TFN", "AUTFNRecognizer"},
	{"ZA_ID_NUMBER", "ZAIDNumberRecognizer"},
	{"CREDIT_CARD", "CreditCardRecognizer"},
	{"UUID", "UUIDRecognizer"},
	{"GEO_COORDINATES", "GeoCoordinatesRecognizer"},
	{"DENY_LIST", "DenyListScanner"},
	{"URL", "URLRecognizer"},
}

var propertyScores = []float64{0.25, 0.3, 0.41, 0.6, 0.65, 0.85, 0.85, 1.0}

// propertyFindings draws findings on rune boundaries of text: random spans,
// spans nested in or partly overlapping an earlier one, and copies of an
// earlier span with another type or score.
func propertyFindings(r *rand.Rand, text string) []RecognizerResult {
	var bounds []int
	for i := range text {
		bounds = append(bounds, i)
	}
	bounds = append(bounds, len(text))
	pick := func() (int, int) {
		a, b := r.Intn(len(bounds)), r.Intn(len(bounds))
		if a > b {
			a, b = b, a
		}
		if a == b {
			if b+1 < len(bounds) {
				b++
			} else {
				a--
			}
		}
		return bounds[a], bounds[b]
	}
	n := 1 + r.Intn(12)
	var out []RecognizerResult
	for i := 0; i < n; i++ {
		ty := propertyTypes[r.Intn(len(propertyTypes))]
		f := RecognizerResult{EntityType: ty.entity, RecognizerName: ty.recognizer, Score: propertyScores[r.Intn(len(propertyScores))]}
		switch {
		case len(out) > 0 && r.Intn(4) == 0:
			// Identical span, other type or score.
			p := out[r.Intn(len(out))]
			f.Start, f.End = p.Start, p.End
		case len(out) > 0 && r.Intn(3) == 0:
			// Nested in or partly over an earlier span.
			p := out[r.Intn(len(out))]
			s, e := pick()
			if r.Intn(2) == 0 && p.End-p.Start > 1 {
				s, e = p.Start, p.End
				for _, b := range bounds {
					if b > p.Start && b < p.End && r.Intn(2) == 0 {
						if r.Intn(2) == 0 {
							s = b
						} else {
							e = b
						}
					}
				}
				if s >= e {
					s, e = p.Start, p.End
				}
			}
			f.Start, f.End = s, e
		default:
			f.Start, f.End = pick()
		}
		out = append(out, f)
	}
	return out
}

// TestRemoveConflicts_CoverageProperty: on random findings (nested, partly
// overlapping, identical spans, multibyte text) the output covers exactly
// the union of the input spans, has no overlaps, consists of stretches of
// input findings, keeps every finding other than UUID/GEO the legacy scan
// kept, gives UUID/GEO no byte another input covers, and does not depend on
// the input order. RemoveConflictsInText covers every letter and digit of
// the union and nothing outside it.
func TestRemoveConflicts_CoverageProperty(t *testing.T) {
	r := rand.New(rand.NewSource(20261221))
	for iter := 0; iter < 20000; iter++ {
		text := propertyText(r, 1+r.Intn(40))
		in := propertyFindings(r, text)
		label := fmt.Sprintf("iter %d %q %+v", iter, text, in)

		out := RemoveConflicts(append([]RecognizerResult(nil), in...))
		if want, got := coverSet(in), coverSet(out); !reflect.DeepEqual(want, got) {
			t.Fatalf("%s:\ncovered bytes changed: in %d, out %d; out %+v", label, len(want), len(got), out)
		}
		checkNoOverlap(t, label, out)
		checkPiecesOfInputs(t, label, in, out)
		for _, k := range legacyScan(in) {
			if neverEvicts(k) {
				continue // checked below: it yields to any other finding
			}
			found := false
			for _, o := range out {
				if o == k {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s:\nlegacy scan kept %+v, the coverage rule changed or dropped it: %+v", label, k, out)
			}
		}

		// A UUID or GEO output holds only bytes no other input covers.
		var others []RecognizerResult
		for _, f := range in {
			if !neverEvicts(f) {
				others = append(others, f)
			}
		}
		otherCover := coverSet(others)
		for _, o := range out {
			if !neverEvicts(o) {
				continue
			}
			for b := o.Start; b < o.End; b++ {
				if otherCover[b] {
					t.Fatalf("%s:\n%s output %+v holds byte %d that another finding covers: %+v", label, o.EntityType, o, b, out)
				}
			}
		}

		// Order independence: a shuffled input gives the same output.
		sh := append([]RecognizerResult(nil), in...)
		r.Shuffle(len(sh), func(i, j int) { sh[i], sh[j] = sh[j], sh[i] })
		if again := RemoveConflicts(sh); !reflect.DeepEqual(out, again) {
			t.Fatalf("%s:\noutput depends on input order:\n%+v\n%+v", label, out, again)
		}

		// With the text: letters and digits stay covered, nothing outside the
		// union is covered, still no overlaps.
		outT := RemoveConflictsInText(text, append([]RecognizerResult(nil), in...))
		checkNoOverlap(t, label+" (text)", outT)
		checkPiecesOfInputs(t, label+" (text)", in, outT)
		inCover, outCover := coverSet(in), coverSet(outT)
		for i := range outCover {
			if !inCover[i] {
				t.Fatalf("%s:\nRemoveConflictsInText covers byte %d that no input covered", label, i)
			}
		}
		for i, ru := range text {
			if !unicode.IsLetter(ru) && !unicode.IsDigit(ru) {
				continue
			}
			for b := i; b < i+utf8.RuneLen(ru); b++ {
				if inCover[b] && !outCover[b] {
					t.Fatalf("%s:\nRemoveConflictsInText left %q at byte %d uncovered: %+v", label, ru, b, outT)
				}
			}
		}
	}
}

// RemoveConflictsInText drops a leftover stretch with no letter or digit;
// RemoveConflicts, without the text, keeps it.
func TestRemoveConflictsInText_DropsStretchWithoutLetterOrDigit(t *testing.T) {
	const text = "Tel. (030) 1234567"
	open := strings.Index(text, "(")
	wide := RecognizerResult{Start: open, End: len(text), Score: 0.75, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"}
	narrow := RecognizerResult{Start: open + 1, End: len(text), Score: 0.85, EntityType: "PHONE_NUMBER", RecognizerName: "DEPhoneRecognizer"}

	got := RemoveConflictsInText(text, []RecognizerResult{wide, narrow})
	if len(got) != 1 || got[0] != narrow {
		t.Fatalf("with text: got %+v, want only %+v (the lone %q is not PII)", got, narrow, "(")
	}
	got = RemoveConflicts([]RecognizerResult{wide, narrow})
	want := []RecognizerResult{{Start: open, End: open + 1, Score: 0.75, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"}, narrow}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("without text: got %+v, want %+v", got, want)
	}
}

// The reproductions from the integration plan at the resolver level, with
// the recognizers' real names and scores. Each input lost PII in clear text
// before the coverage rule; the expected output keeps the winner and gives
// the rest of the loser back under the loser's type (RemoveConflictsInText;
// the stretch keeps its white space).
func TestRemoveConflicts_Reproductions(t *testing.T) {
	at := func(text, sub string, from int) (int, int) {
		i := strings.Index(text[from:], sub)
		if i < 0 {
			t.Fatalf("%q not in %q", sub, text)
		}
		return from + i, from + i + len(sub)
	}
	f := func(text, sub string, entity, rec string, score float64) RecognizerResult {
		s, e := at(text, sub, 0)
		return RecognizerResult{Start: s, End: e, Score: score, EntityType: entity, RecognizerName: rec}
	}
	piece := func(r RecognizerResult, text, sub string) RecognizerResult {
		s, e := at(text, sub, r.Start)
		r.Start, r.End = s, e
		return r
	}
	type tc struct {
		name, text string
		in         []RecognizerResult
		want       func(text string, in []RecognizerResult) []RecognizerResult
	}
	cases := []tc{
		{
			name: "deny Anna inside PERSON Anna Schulz",
			text: "Die Patientin Anna Schulz wurde aufgenommen.",
			in: func() []RecognizerResult {
				x := "Die Patientin Anna Schulz wurde aufgenommen."
				return []RecognizerResult{f(x, "Anna", "DENY_LIST", "DenyListScanner", 1.0), f(x, "Anna Schulz", "PERSON", "DEAnomalyRecognizer", 0.85)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{in[0], piece(in[1], x, " Schulz")}
			},
		},
		{
			name: "Herr Thomas Becker with deny Becker",
			text: "Herr Thomas Becker",
			in: func() []RecognizerResult {
				x := "Herr Thomas Becker"
				return []RecognizerResult{
					f(x, "Herr Thomas Becker", "PERSON", "DEAnomalyRecognizer", 0.65),
					f(x, "Thomas Becker", "PERSON", "DEAnomalyRecognizer", 0.85),
					f(x, "Becker", "DENY_LIST", "DenyListScanner", 1.0),
				}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{piece(in[0], x, "Herr "), piece(in[1], x, "Thomas "), in[2]}
			},
		},
		{
			name: "SIN then street",
			text: "SIN 712 345 677 Main Street",
			in: func() []RecognizerResult {
				x := "SIN 712 345 677 Main Street"
				return []RecognizerResult{f(x, "712 345 677", "CA_SIN", "CASINRecognizer", 0.9), f(x, "677 Main Street", "STREET_ADDRESS", "ENStreetRecognizer", 0.85)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{in[0], piece(in[1], x, " Main Street")}
			},
		},
		{
			name: "full-width phone, DE prefix wins",
			text: "＋４９１－５５８．７４９－８３１７",
			in: func() []RecognizerResult {
				x := "＋４９１－５５８．７４９－８３１７"
				return []RecognizerResult{f(x, "＋４９１－５５８", "PHONE_NUMBER", "DEPhoneRecognizer", 0.85), f(x, x, "PHONE_NUMBER", "PhoneRecognizer", 0.75)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{in[0], piece(in[1], x, "．７４９－８３１７")}
			},
		},
		{
			name: "UUID below threshold 0.30 must not evict a PERSON",
			text: "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20",
			in: func() []RecognizerResult {
				x := "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20"
				return []RecognizerResult{f(x, "Kowalczyk-cafebabe-", "PERSON", "ENAnomalyRecognizer", 0.25), f(x, "cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20", "UUID", "UUIDRecognizer", 0.3)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{in[0], piece(in[1], x, "7d1e-4b2a-9f3c-5e8d1a6b4c20")}
			},
		},
		{
			name: "social handle #Jane vs PERSON Jane Doe",
			text: "Follow #Jane Doe on Instagram",
			in: func() []RecognizerResult {
				x := "Follow #Jane Doe on Instagram"
				return []RecognizerResult{f(x, "#Jane", "ORGANIZATION", "SocialHandleRecognizer", 0.78), f(x, "Jane Doe", "PERSON", "DEAnomalyRecognizer", 0.65)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{in[0], piece(in[1], x, " Doe")}
			},
		},
		{
			name: "Aadhaar on the last group of a UUID",
			text: "request 123e4567-e89b-12d3-a456-426614174000 done",
			in: func() []RecognizerResult {
				x := "request 123e4567-e89b-12d3-a456-426614174000 done"
				return []RecognizerResult{f(x, "123e4567-e89b-12d3-a456-426614174000", "UUID", "UUIDRecognizer", 0.3), f(x, "426614174000", "IN_AADHAAR", "INAadhaarRecognizer", 1.0)}
			}(),
			want: func(x string, in []RecognizerResult) []RecognizerResult {
				return []RecognizerResult{piece(in[0], x, "123e4567-e89b-12d3-a456-"), in[1]}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := c.want(c.text, c.in)
			before := legacyScan(c.in)
			if reflect.DeepEqual(coverSet(before), coverSet(c.in)) {
				t.Fatalf("legacy scan already covers the whole input: not a reproduction")
			}
			for _, order := range [][]RecognizerResult{c.in, reversed(c.in)} {
				got := RemoveConflictsInText(c.text, append([]RecognizerResult(nil), order...))
				if !reflect.DeepEqual(got, want) {
					t.Errorf("got  %s\nwant %s", show(c.text, got), show(c.text, want))
				}
			}
		})
	}
}

func reversed(in []RecognizerResult) []RecognizerResult {
	out := make([]RecognizerResult, len(in))
	for i, r := range in {
		out[len(in)-1-i] = r
	}
	return out
}

func show(text string, fs []RecognizerResult) string {
	var parts []string
	for _, f := range fs {
		parts = append(parts, fmt.Sprintf("%s/%s %.2f %q", f.EntityType, f.RecognizerName, f.Score, text[f.Start:f.End]))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// UUID and GEO_COORDINATES never displace an overlapping finding, whatever
// the scores, in both sort orders; they keep what the other does not cover.
func TestShouldReplace_UUIDAndGeoNeverEvict(t *testing.T) {
	for _, entity := range []string{"UUID", "GEO_COORDINATES"} {
		detect := RecognizerResult{Start: 0, End: 20, Score: 0.3, EntityType: entity, RecognizerName: "R"}
		for _, other := range []RecognizerResult{
			{Start: 0, End: 20, Score: 0.1, EntityType: "PERSON", RecognizerName: "ENAnomalyRecognizer"},
			{Start: 0, End: 20, Score: 0.3, EntityType: "ID", RecognizerName: "GLiNERRecognizer"},
			{Start: 5, End: 30, Score: 0.2, EntityType: "URL", RecognizerName: "URLRecognizer"},
			{Start: 15, End: 20, Score: 1.0, EntityType: "IN_AADHAAR", RecognizerName: "INAadhaarRecognizer"},
		} {
			if shouldReplace(other, detect) {
				t.Errorf("%s replaced %+v", entity, other)
			}
			if !shouldReplace(detect, other) {
				t.Errorf("%+v did not replace %s", other, entity)
			}
			got := RemoveConflicts([]RecognizerResult{detect, other})
			found := false
			for _, g := range got {
				if g == other {
					found = true
				}
			}
			if !found {
				t.Errorf("%s vs %+v: other finding not kept whole: %+v", entity, other, got)
			}
			if !reflect.DeepEqual(coverSet(got), coverSet([]RecognizerResult{detect, other})) {
				t.Errorf("%s vs %+v: coverage changed: %+v", entity, other, got)
			}
		}
	}
	// Between the two detect-only types the ordinary rules apply.
	uuid := RecognizerResult{Start: 0, End: 10, Score: 0.3, EntityType: "UUID", RecognizerName: "UUIDRecognizer"}
	geo := RecognizerResult{Start: 5, End: 15, Score: 0.35, EntityType: "GEO_COORDINATES", RecognizerName: "GeoCoordinatesRecognizer"}
	if !shouldReplace(uuid, geo) || shouldReplace(geo, uuid) {
		t.Error("UUID vs GEO_COORDINATES should resolve by score")
	}
}

// SortResults keeps the old order (start, score desc, length desc) and
// breaks exact ties by validated-structured first, then EntityType, then
// RecognizerName.
func TestSortResults_TieBreak(t *testing.T) {
	in := []RecognizerResult{
		{Start: 0, End: 9, Score: 1, EntityType: "PHONE_NUMBER", RecognizerName: "PhoneRecognizer"},
		{Start: 0, End: 9, Score: 1, EntityType: "UK_NHS", RecognizerName: "UKNHSRecognizer"},
		{Start: 0, End: 9, Score: 1, EntityType: "AU_TFN", RecognizerName: "AUTFNRecognizer"},
		{Start: 0, End: 9, Score: 1, EntityType: "ID", RecognizerName: "ZRecognizer"},
		{Start: 0, End: 9, Score: 1, EntityType: "ID", RecognizerName: "ARecognizer"},
		{Start: 0, End: 12, Score: 1, EntityType: "Z", RecognizerName: "Z"},
		{Start: 0, End: 9, Score: 1.5, EntityType: "Z", RecognizerName: "Z"},
		{Start: 1, End: 2, Score: 9, EntityType: "A", RecognizerName: "A"},
	}
	want := []string{"Z/1.5", "Z/1", "AU_TFN/1", "UK_NHS/1", "ID/1/ARecognizer", "ID/1/ZRecognizer", "PHONE_NUMBER/1", "A/9"}
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 200; i++ {
		s := append([]RecognizerResult(nil), in...)
		r.Shuffle(len(s), func(a, b int) { s[a], s[b] = s[b], s[a] })
		SortResults(s)
		var got []string
		for _, x := range s {
			k := fmt.Sprintf("%s/%g", x.EntityType, x.Score)
			if x.EntityType == "ID" {
				k += "/" + x.RecognizerName
			}
			got = append(got, k)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
}

// The tie pairs seen on the bench corpora resolve to one label whatever the
// input order (the engine collects findings in completion order).
func TestRemoveConflicts_TiePairsDeterministic(t *testing.T) {
	pairs := []struct {
		a, b RecognizerResult
		want string
	}{
		{RecognizerResult{0, 9, 1, "AU_ACN", "AUACNRecognizer"}, RecognizerResult{0, 9, 1, "AU_TFN", "AUTFNRecognizer"}, "AU_ACN"},
		{RecognizerResult{0, 12, 1, "UK_NHS", "UKNHSRecognizer"}, RecognizerResult{0, 12, 1, "PHONE_NUMBER", "PhoneRecognizer"}, "UK_NHS"},
		{RecognizerResult{0, 10, 1, "UK_NHS", "UKNHSRecognizer"}, RecognizerResult{0, 10, 1, "AU_MEDICARE", "AUMedicareRecognizer"}, "AU_MEDICARE"},
		{RecognizerResult{0, 13, 1, "ZA_ID_NUMBER", "ZAIDNumberRecognizer"}, RecognizerResult{0, 13, 1, "CREDIT_CARD", "CreditCardRecognizer"}, "ZA_ID_NUMBER"},
		{RecognizerResult{0, 11, 0.85, "US_SSN", "USSocialSecurityRecognizer"}, RecognizerResult{0, 11, 0.85, "ID", "DEClinicalIDRecognizer"}, "ID"},
		{RecognizerResult{0, 8, 0.85, "MEDICAL_LICENSE", "MedicalLicenseRecognizer"}, RecognizerResult{0, 8, 0.85, "ID", "DEClinicalIDRecognizer"}, "ID"},
		{RecognizerResult{0, 8, 0.85, "IN_PASSPORT", "INPassportRecognizer"}, RecognizerResult{0, 8, 0.85, "ID", "DEClinicalIDRecognizer"}, "ID"},
		{RecognizerResult{0, 17, 0.65, "LOCATION", "DEPlaceRecognizer"}, RecognizerResult{0, 17, 0.65, "PERSON", "DEAnomalyRecognizer"}, "LOCATION"},
	}
	for _, p := range pairs {
		for _, in := range [][]RecognizerResult{{p.a, p.b}, {p.b, p.a}} {
			got := RemoveConflicts(in)
			if len(got) != 1 || got[0].EntityType != p.want {
				t.Errorf("%s vs %s: got %+v, want %s", p.a.EntityType, p.b.EntityType, got, p.want)
			}
		}
	}
}

// The conflict callback reports the pairs of the first scan only, so the
// metric counts what it counted before the coverage rule.
func TestRemoveConflictsWithCallback_CountsInputConflictsOnly(t *testing.T) {
	in := []RecognizerResult{
		{Start: 0, End: 18, Score: 0.65, EntityType: "PERSON", RecognizerName: "DEAnomalyRecognizer"},
		{Start: 5, End: 18, Score: 0.85, EntityType: "PERSON", RecognizerName: "DEAnomalyRecognizer"},
		{Start: 12, End: 18, Score: 1.0, EntityType: "DENY_LIST", RecognizerName: "DenyListScanner"},
	}
	n := 0
	got := RemoveConflictsWithCallback(append([]RecognizerResult(nil), in...), func(_, _ RecognizerResult) { n++ })
	if n != 2 {
		t.Errorf("callback fired %d times, want 2 (one per pair the first scan examines)", n)
	}
	if len(got) != 3 {
		t.Errorf("got %+v, want the deny hit plus two leftover PERSON stretches", got)
	}
}

// A long loser cut by many winners comes back as one stretch per gap, and
// many nested losers over the same gaps resolve in one sweep.
func TestRemoveConflicts_ManyGaps(t *testing.T) {
	const n = 2000
	in := []RecognizerResult{{Start: 0, End: 3 * n, Score: 0.3, EntityType: "URL", RecognizerName: "URLRecognizer"}}
	for i := 0; i < n; i++ {
		in = append(in, RecognizerResult{Start: 3*i + 1, End: 3*i + 2, Score: 1, EntityType: "DENY_LIST", RecognizerName: "DenyListScanner"})
	}
	got := RemoveConflicts(in)
	if len(got) != 2*n+1 {
		t.Fatalf("got %d findings, want %d", len(got), 2*n+1)
	}
	for i := 0; i < 50; i++ {
		in = append(in, RecognizerResult{Start: i, End: 3*n - i, Score: 0.3 + float64(i)/100, EntityType: "PERSON", RecognizerName: "DEAnomalyRecognizer"})
	}
	got = RemoveConflicts(in)
	if !reflect.DeepEqual(coverSet(got), coverSet(in)) {
		t.Fatal("coverage changed")
	}
}

// Many wide losers over the same many gaps: the leftover sweep must not
// build one piece per loser and gap. 1,000 wide findings over 10,000
// narrow winners would be 10 million pieces (about 560 MB) that way; the
// sweep allocates a few MB. A staircase of nested losers must not cost one
// pass per step either.
func TestRemoveConflicts_LeftoverCostIsBounded(t *testing.T) {
	const wide, narrow = 1000, 10000
	var in []RecognizerResult
	for i := 0; i < wide; i++ {
		in = append(in, RecognizerResult{Start: 0, End: 2 * narrow, Score: 0.5, EntityType: "CUSTOM", RecognizerName: fmt.Sprintf("Wide%d", i)})
	}
	for i := 0; i < narrow; i++ {
		in = append(in, RecognizerResult{Start: 2*i + 1, End: 2*i + 2, Score: 0.9, EntityType: "ID", RecognizerName: "Digit"})
	}
	for i := 0; i < 4000; i++ {
		in = append(in, RecognizerResult{Start: 2*narrow + i, End: 2*narrow + 8000 - i, Score: 0.3 + float64(i)*1e-5, EntityType: "PERSON", RecognizerName: "Stair"})
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := RemoveConflicts(append([]RecognizerResult(nil), in...))
	runtime.ReadMemStats(&after)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 64<<20 {
		t.Errorf("RemoveConflicts allocated %d MB for %d findings; the leftover pass is not linear", alloc>>20, len(in))
	}
	if !reflect.DeepEqual(coverSet(got), coverSet(in)) {
		t.Fatal("coverage changed")
	}
	checkNoOverlap(t, "bounded", got)
}

// A stretch that a UUID loser and another loser both cover goes to the
// other one, even when the UUID scores higher: UUID is detect-only (Keep),
// so a stretch it took would stay in clear text. Threshold-0 shape: a
// PERSON (0.25) over part of a UUID (0.30), an Aadhaar (1.0) on its tail.
func TestRemoveConflicts_UUIDNeverTakesALeftoverStretch(t *testing.T) {
	for _, entity := range []string{"UUID", "GEO_COORDINATES"} {
		detect := RecognizerResult{Start: 0, End: 40, Score: 0.3, EntityType: entity, RecognizerName: "R"}
		person := RecognizerResult{Start: 5, End: 35, Score: 0.25, EntityType: "PERSON", RecognizerName: "ENAnomalyRecognizer"}
		aadhaar := RecognizerResult{Start: 30, End: 40, Score: 1, EntityType: "IN_AADHAAR", RecognizerName: "INAadhaarRecognizer"}
		got := RemoveConflicts([]RecognizerResult{detect, person, aadhaar})
		want := []RecognizerResult{
			{Start: 0, End: 5, Score: 0.3, EntityType: entity, RecognizerName: "R"},
			{Start: 5, End: 30, Score: 0.25, EntityType: "PERSON", RecognizerName: "ENAnomalyRecognizer"},
			aadhaar,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", entity, got, want)
		}
	}
}

// A loser that lost to an earlier finding and runs into a UUID was never
// compared with the UUID, so the scan keeps the UUID whole. The bytes the
// two share still go to the loser, and the UUID keeps the rest
// (default-engine shape: deny "Kowal" in "Kowalczyk-cafebabe-<uuid>").
func TestRemoveConflicts_KeptUUIDYieldsToALoserItNeverMet(t *testing.T) {
	for _, entity := range []string{"UUID", "GEO_COORDINATES"} {
		org := RecognizerResult{Start: 8, End: 18, Score: 0.3, EntityType: "ORGANIZATION", RecognizerName: "GLiNERFlatNERRecognizer"}
		sin := RecognizerResult{Start: 16, End: 26, Score: 0.1, EntityType: "CA_SIN", RecognizerName: "CASINRecognizer"}
		detect := RecognizerResult{Start: 19, End: 30, Score: 0.3, EntityType: entity, RecognizerName: "R"}
		got := RemoveConflicts([]RecognizerResult{org, sin, detect})
		want := []RecognizerResult{
			org,
			{Start: 18, End: 26, Score: 0.1, EntityType: "CA_SIN", RecognizerName: "CASINRecognizer"},
			{Start: 26, End: 30, Score: 0.3, EntityType: entity, RecognizerName: "R"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", entity, got, want)
		}
	}
}

// A stretch cut through a multibyte rune (a recognizer that returned a
// mid-rune offset) is not "no letter or digit": RemoveConflictsInText keeps
// it, so no byte of the rune is left uncovered.
func TestRemoveConflictsInText_KeepsAStretchCutThroughARune(t *testing.T) {
	const text = "ä中x" // ä = 2 bytes, 中 = 3 bytes
	winner := RecognizerResult{Start: 0, End: 3, Score: 1, EntityType: "DENY_LIST", RecognizerName: "DenyListScanner"}
	loser := RecognizerResult{Start: 0, End: 5, Score: 0.5, EntityType: "PERSON", RecognizerName: "DEAnomalyRecognizer"}
	got := RemoveConflictsInText(text, []RecognizerResult{winner, loser})
	if want := coverSet([]RecognizerResult{loser}); !reflect.DeepEqual(coverSet(got), want) {
		t.Fatalf("got %+v, want bytes [0,5) covered", got)
	}
}

// The leftover sweep runs in O(n log n) time, not O(stretches x losers): a
// staircase of losers [0, 2i+2), the shorter the stronger, cut by a winner
// on every odd byte. At the stretch [2k, 2k+1) losers k..n-1 are open and
// loser k is the strongest of them, so a search for the owner that walks
// the losers in rank order, or over every open one, costs O(n) per stretch.
// Four times the findings may cost about four to five times the time; such
// a search costs sixteen. The best of three runs per size keeps a stray GC
// pause out of the ratio.
func TestRemoveConflicts_LeftoverTimeScales(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	build := func(n int) []RecognizerResult {
		in := make([]RecognizerResult, 0, 2*n)
		for i := 0; i < n; i++ {
			in = append(in, RecognizerResult{Start: 0, End: 2*i + 2, Score: 0.5 - float64(i)*1e-7, EntityType: "CUSTOM", RecognizerName: "Stair"})
			in = append(in, RecognizerResult{Start: 2*i + 1, End: 2*i + 2, Score: 0.9, EntityType: "ID", RecognizerName: "Digit"})
		}
		return in
	}
	best := func(n int) time.Duration {
		in := build(n)
		d := time.Duration(1<<63 - 1)
		for k := 0; k < 3; k++ {
			c := append([]RecognizerResult(nil), in...)
			start := time.Now()
			RemoveConflicts(c)
			if e := time.Since(start); e < d {
				d = e
			}
		}
		return d
	}
	small, large := best(10000), best(40000)
	t.Logf("10,000 pairs %v, 40,000 pairs %v", small, large)
	if ratio := float64(large) / float64(small); ratio > 8 {
		t.Errorf("4x the findings took %.1fx the time (%v vs %v); the leftover sweep is not O(n log n)", ratio, large, small)
	}
}
