package presidiocompat

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// testdata/python_classes.json lists, per code point, what `regex`'s \w, \s
// and \d match (plain and ASCII), generated in Python. Code points Go's
// tables lack are skipped.
func assignedInGo(r rune) bool {
	return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z,
		unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

func TestPyClasses_MatchPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/python_classes.json")
	if err != nil {
		t.Fatal(err)
	}
	var py map[string]json.RawMessage
	if err := json.Unmarshal(raw, &py); err != nil {
		t.Fatal(err)
	}
	ranges := func(k string) [][2]rune {
		var r [][2]rune
		if err := json.Unmarshal(py[k], &r); err != nil {
			t.Fatal(k, err)
		}
		return r
	}
	in := func(rs [][2]rune, r rune) bool {
		for _, x := range rs {
			if x[0] <= r && r <= x[1] {
				return true
			}
		}
		return false
	}
	classes := map[string]func(rune) bool{
		"word":        func(r rune) bool { return isPyWord(r, false) },
		"word_ascii":  func(r rune) bool { return isPyWord(r, true) },
		"space":       func(r rune) bool { return unicode.Is(unicode.White_Space, r) },
		"space_ascii": func(r rune) bool { return unicode.Is(asciiSpace, r) },
		"digit":       func(r rune) bool { return unicode.Is(unicode.Nd, r) },
		"digit_ascii": func(r rune) bool { return unicode.Is(asciiDigit, r) },
	}
	compiled := map[string]string{"word": `\w`, "word_ascii": `\w`, "space": `\s`, "space_ascii": `\s`, "digit": `\d`, "digit_ascii": `\d`}
	for name, pred := range classes {
		want := ranges(name)
		flags := 0
		if strings.HasSuffix(name, "_ascii") {
			flags = pyASCII
		}
		re, aerr := compileRequestRegex(compiled[name], flags, name, maxRegexBytes)
		if aerr != nil {
			t.Fatal(aerr)
		}
		neg, aerr := compileRequestRegex(strings.ToUpper(compiled[name]), flags, name, maxRegexBytes)
		if aerr != nil {
			t.Fatal(aerr)
		}
		inSet, aerr := compileRequestRegex("["+compiled[name]+"]", flags, name, maxRegexBytes)
		if aerr != nil {
			t.Fatal(aerr)
		}
		negInSet, aerr := compileRequestRegex("["+strings.ToUpper(compiled[name])+"]", flags, name, maxRegexBytes)
		if aerr != nil {
			t.Fatal(aerr)
		}
		bad := 0
		for r := rune(0); r <= unicode.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF || !assignedInGo(r) {
				continue
			}
			w := in(want, r)
			if pred(r) != w {
				bad++
				if bad < 5 {
					t.Errorf("%s: %U: anonde %v, Python %v", name, r, pred(r), w)
				}
			}
			if r%97 == 0 {
				s := string(r)
				for _, c := range []struct {
					re   *pyRegex
					want bool
				}{{re, w}, {neg, !w}, {inSet, w}, {negInSet, !w}} {
					if got, _ := c.re.search(s, nil); got != c.want {
						t.Errorf("%s compiled: %U matched %v, want %v", name, r, got, c.want)
					}
				}
			}
		}
	}
}

// Compares ad-hoc matches with regex.finditer results
// (testdata/presidio_vectors.json, "patterns").
func TestPatterns_MatchPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/presidio_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Patterns []struct {
			Pattern string   `json:"pattern"`
			Flags   int      `json:"flags"`
			Text    string   `json:"text"`
			Spans   [][2]int `json:"spans"`
		} `json:"patterns"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Patterns) < 20 {
		t.Fatalf("only %d pattern vectors", len(v.Patterns))
	}
	for _, c := range v.Patterns {
		re, aerr := compileRequestRegex(c.Pattern, c.Flags, "test", maxRegexBytes)
		if aerr != nil {
			t.Errorf("%q flags %d: %v", c.Pattern, c.Flags, aerr.msg)
			continue
		}
		spans, err := re.findAll(c.Text, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := byteSpansToRunes(c.Text, spans)
		if len(got) == 0 && len(c.Spans) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.Spans) {
			t.Errorf("%q flags %d on %q:\n got %v\nwant %v", c.Pattern, c.Flags, c.Text, got, c.Spans)
		}
	}
}

// Python repeats RE2 reads as literal text (non-empty regex.finditer spans).
func TestTranslate_PythonRepeats(t *testing.T) {
	for _, c := range []struct {
		pattern, text string
		want          [][2]int
	}{
		{`\d{,}`, "id 12345", [][2]int{{3, 8}}},
		{`a{01,03}`, "aaaa", [][2]int{{0, 3}, {3, 4}}},
		{`\d{,4}`, "id 12345", [][2]int{{3, 7}, {7, 8}}},
		{`a{x}`, "a{x}", [][2]int{{0, 4}}},
	} {
		re, aerr := compileRequestRegex(c.pattern, defaultRegexFlags, "test", maxRegexBytes)
		if aerr != nil {
			t.Errorf("%q: %v", c.pattern, aerr.msg)
			continue
		}
		spans, err := re.findAll(c.text, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := byteSpansToRunes(c.text, spans); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q on %q: got %v, want %v", c.pattern, c.text, got, c.want)
		}
	}
}

// $ without MULTILINE: anonde matches before every newline, a superset of
// Python's matches.
func TestPatterns_DollarWithoutMultilineIsASuperset(t *testing.T) {
	re, aerr := compileRequestRegex(`\d$`, 0, "test", maxRegexBytes)
	if aerr != nil {
		t.Fatal(aerr)
	}
	got, _ := re.findAll("a1\nb2\n", nil)
	// Python: [(4, 5)].
	if !reflect.DeepEqual(got, [][2]int{{1, 2}, {4, 5}}) {
		t.Errorf("got %v", got)
	}
}

// With the ASCII flag the matcher must agree with Go's regexp on ASCII text.
func TestMatcher_AgreesWithGoRegexpOnASCII(t *testing.T) {
	patterns := []string{
		`\d{3}-\d{4}`, `[A-Z][a-z]+`, `\b\w+@\w+\.com\b`, `(ab|a)(c|bcd)`, `a+?b`, `(?:x|xy)z`,
		`\bfoo\b|\bfoobar\b`, `\B\d\B`, `^\w+`, `\w+$`, `[^ ]+`, `(a|ab)(c|bcd)(d*)`,
		`x*y`, `(?:[a-c]{2,3}){1,2}`, `\s+\S`, `.{2}\b`, `(?s).\n.`, `[[:punct:]]` + "|z",
	}
	rng := rand.New(rand.NewSource(1))
	alphabet := "abcdxyz ABZ019_-.@\n"
	for _, p := range patterns {
		flags := pyASCII | pyMultiline
		var re *pyRegex
		var aerr *apiError
		if strings.Contains(p, "[[:") {
			continue // POSIX classes are refused, see TestTranslate_Refuses
		}
		re, aerr = compileRequestRegex(p, flags, "test", maxRegexBytes)
		if aerr != nil {
			t.Fatalf("%q: %v", p, aerr.msg)
		}
		goRE := regexp.MustCompile("(?m)" + p)
		for n := 0; n < 300; n++ {
			b := make([]byte, rng.Intn(40))
			for i := range b {
				b[i] = alphabet[rng.Intn(len(alphabet))]
			}
			text := string(b)
			var want [][2]int
			for _, loc := range goRE.FindAllStringIndex(text, -1) {
				if loc[1] > loc[0] {
					want = append(want, [2]int{loc[0], loc[1]})
				}
			}
			got, err := re.findAll(text, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 && len(want) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%q on %q:\n got %v\nwant %v", p, text, got, want)
			}
		}
	}
}

func TestTranslate_RefusesWhatRE2CannotRun(t *testing.T) {
	for _, p := range []string{
		`(?<=a)b`, `(?<!a)b`, `a(?=b)`, `a(?!b)`, `(a)\1`, `(?P<x>a)(?P=x)`, `(?>ab)`, `a*+`,
		`\Qa.b\E`, `[[:alpha:]]`, `(?x) a b`, `a\`, `[abc`, `\p{Alphabetic}`, `\N{DIGIT ONE}`,
		`(?(1)a|b)`, `(?#comment)a`, `\u12`, `(?:12345){e<=1}`, `a{s<=1}`, `a{e}`,
	} {
		if _, aerr := compileRequestRegex(p, defaultRegexFlags, "test", maxRegexBytes); aerr == nil {
			t.Errorf("%q compiled; want 400", p)
		} else if aerr.status != 400 {
			t.Errorf("%q: status %d", p, aerr.status)
		}
	}
	for _, p := range []string{`ID-\d{,4}`, `\d{3}\Z`, `\u00e9`, `\U0001F44D`, `(?P<zip>\d{5})`, `(?<zip>\d{5})`, `(?i:abc)`, `[\w.-]+`, `\x41\x{42}`, `\p{Greek}+`} {
		if _, aerr := compileRequestRegex(p, defaultRegexFlags, "test", maxRegexBytes); aerr != nil {
			t.Errorf("%q: %v", p, aerr.msg)
		}
	}
	for _, f := range []int{64, 4, 256, 32 | 128, -1} {
		if _, aerr := compileRequestRegex(`a`, f, "test", maxRegexBytes); aerr == nil {
			t.Errorf("flags %d accepted", f)
		}
	}
}

func TestMatcher_StopsOnBudget(t *testing.T) {
	re, aerr := compileRequestRegex(`(a|b|c|d)+x`, 0, "test", maxRegexBytes)
	if aerr != nil {
		t.Fatal(aerr)
	}
	text := strings.Repeat("abcd", 50000)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := re.findAll(text, &matchBudget{ctx: ctx}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: err %v", err)
	}
	past := &matchBudget{ctx: context.Background(), deadline: time.Now().Add(-time.Second)}
	if _, err := re.findAll(text, past); !errors.Is(err, errRegexBudget) {
		t.Errorf("past deadline: err %v", err)
	}
}

// pyAllCases must give the cases `regex` matches under IGNORECASE
// (testdata/python_classes.json "allcases"), Unicode and ASCII; code points
// Go lacks are left out on both sides.
func TestPyAllCases_MatchPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/python_classes.json")
	if err != nil {
		t.Fatal(err)
	}
	var py struct {
		AllCases      [][]json.RawMessage `json:"allcases"`
		AllCasesASCII [][]json.RawMessage `json:"allcases_ascii"`
	}
	if err := json.Unmarshal(raw, &py); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct {
		name  string
		ascii bool
		rows  [][]json.RawMessage
	}{{"unicode", false, py.AllCases}, {"ascii", true, py.AllCasesASCII}} {
		want := map[rune][]rune{}
		for _, row := range mode.rows {
			var r rune
			var cs []rune
			if json.Unmarshal(row[0], &r) != nil || json.Unmarshal(row[1], &cs) != nil {
				t.Fatalf("%s: bad row %s", mode.name, row)
			}
			want[r] = cs
		}
		if len(want) < 50 {
			t.Fatalf("%s: only %d rows", mode.name, len(want))
		}
		bad := 0
		for r := rune(0); r <= unicode.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				continue
			}
			if !assignedInGo(r) {
				continue
			}
			w := []rune{r}
			if cs, ok := want[r]; ok {
				w = slices.DeleteFunc(slices.Clone(cs), func(c rune) bool { return !assignedInGo(c) })
			}
			if got := pyAllCases(r, mode.ascii); !reflect.DeepEqual(got, w) {
				if bad++; bad < 5 {
					t.Errorf("%s %U: anonde %U, Python %U", mode.name, r, got, w)
				}
			}
			if !mode.ascii && len(w) > 1 && r >= foldCaseLimit {
				t.Errorf("%U has a second case above foldCaseLimit", r)
			}
		}
	}
	// \w \d \s are closed under the case pairs, so the translator leaves them
	// unfolded.
	for name, cls := range map[string]string{"w": `[\w]`, "d": `[\d]`, "s": `[\s]`} {
		for _, ascii := range []bool{false, true} {
			flags := 0
			if ascii {
				flags = pyASCII
			}
			re2, err := translatePython(cls, flags)
			if err != nil {
				t.Fatal(err)
			}
			set, err := parseClass(re2)
			if err != nil {
				t.Fatal(err)
			}
			if got := foldClosure(set, ascii); !reflect.DeepEqual(got, set) {
				t.Errorf(`\%s (ascii %v) is not closed under case folding`, name, ascii)
			}
		}
	}
}

func TestCompile_RefusesHugePrograms(t *testing.T) {
	huge := `(?:` + strings.Repeat("a?", 200) + `){1000}`
	_, aerr := compileRequestRegex(huge, defaultRegexFlags, "test", maxRegexBytes)
	if aerr == nil || !strings.Contains(aerr.msg, "instructions") {
		t.Errorf("got %v, want a 400 naming the instruction cap", aerr)
	}
}

// Detection reads $ wider, the allow list narrower; neither lets through
// what Python would catch.
func TestDollar_AllowListIsNarrower(t *testing.T) {
	allow, aerr := compileAllowRegex(`^jane$`, 18, "test", maxRegexBytes)
	if aerr != nil {
		t.Fatal(aerr)
	}
	detect, aerr := compileRequestRegex(`^jane$`, 18, "test", maxRegexBytes)
	if aerr != nil {
		t.Fatal(aerr)
	}
	for _, c := range []struct {
		text          string
		allow, detect bool
	}{
		{"jane", true, true},
		{"jane\nmüller", false, true}, // Python: no match
	} {
		if got, _ := allow.search(c.text, nil); got != c.allow {
			t.Errorf("allow list on %q: %v", c.text, got)
		}
		if got, _ := detect.search(c.text, nil); got != c.detect {
			t.Errorf("pattern on %q: %v", c.text, got)
		}
	}
}
