package content

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestVisitAllJSONStringLeaves_IncludesShadowedValues(t *testing.T) {
	t.Parallel()
	src := `{"a":"x","a":"y","b":{"c":"z"},"b":"w","arr":["p",1,true,null,{"q":"r"}],"k":2}`
	var got []string
	err := VisitAllJSONStringLeaves(src, func(value string, base int) error {
		if src[base:base+len(value)] != value {
			t.Errorf("base %d does not locate %q", base, value)
		}
		got = append(got, value)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"x", "y", "z", "w", "p", "r"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("visited %q, want %q", got, want)
	}
}

func TestVisitAllJSONStringLeaves_InvalidJSONVisitsNothing(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{`{"a":"x"`, `{"a":"x"} {"b":"y"}`, `{"a":"x",}`, `["x" "y"]`, ``} {
		calls := 0
		err := VisitAllJSONStringLeaves(bad, func(string, int) error { calls++; return nil })
		if !IsJSONParseError(err) {
			t.Errorf("%q: err = %v, want a JSONParseError", bad, err)
		}
		if calls != 0 {
			t.Errorf("%q: %d callbacks before the parse error", bad, calls)
		}
	}
}

func TestVisitAllJSONStringLeaves_CallbackErrorStopsWalk(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	calls := 0
	err := VisitAllJSONStringLeaves(`["a","b","c"]`, func(string, int) error {
		calls++
		if calls == 2 {
			return boom
		}
		return nil
	})
	if err != boom {
		t.Fatalf("err = %v, want the callback error unwrapped", err)
	}
	if calls != 2 {
		t.Fatalf("walk continued after the error: %d calls", calls)
	}
}

// TestJSONParseError_TypedAndMessageUnchanged: every JSON transform
// reports invalid input as a JSONParseError carrying the existing
// "parse json content: " message, and a callback error as itself.
func TestJSONParseError_TypedAndMessageUnchanged(t *testing.T) {
	t.Parallel()
	id := func(s string) (string, error) { return s, nil }
	idAt := func(s string, _ int) (string, error) { return s, nil }
	for _, bad := range []string{`{broken`, `{"a":1} x`} {
		_, err1 := TransformJSONStringLeaves(bad, id)
		_, err2 := TransformJSONStringLeavesAt(bad, idAt)
		for _, err := range []error{err1, err2} {
			if !IsJSONParseError(err) || !strings.HasPrefix(err.Error(), "parse json content: ") {
				t.Errorf("%q: err = %v, want a JSONParseError prefixed %q", bad, err, "parse json content: ")
			}
		}
	}
	boom := errors.New("boom")
	_, err := TransformJSONStringLeavesAt(`{"a":"x"}`, func(string, int) (string, error) { return "", boom })
	if IsJSONParseError(err) || !errors.Is(err, boom) {
		t.Fatalf("callback err = %v, want boom and not a JSONParseError", err)
	}
}

// TestTransformLines_FallbackOnlyOnParseError: logs mode re-runs a line
// as text only when it is not valid JSON, and ndjson prefixes only parse
// errors. A callback error from a valid JSON line propagates unchanged.
func TestTransformLines_FallbackOnlyOnParseError(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	failing := func(line string) (string, error) {
		return TransformJSONStringLeaves(line, func(string) (string, error) { return "", boom })
	}
	failingAt := func(line string, _ int) (string, error) { return failing(line) }
	parsing := func(line string) (string, error) {
		return TransformJSONStringLeaves(line, func(s string) (string, error) { return strings.ToUpper(s), nil })
	}
	parsingAt := func(line string, _ int) (string, error) { return parsing(line) }
	textCalls := 0
	text := func(line string) (string, error) { textCalls++; return "T[" + line + "]", nil }
	textAt := func(line string, _ int) (string, error) { return text(line) }

	for _, forceJSON := range []bool{false, true} {
		textCalls = 0
		_, err1 := TransformLines(`{"a":"x"}`+"\n", forceJSON, failing, text)
		_, err2 := TransformLinesAt(`{"a":"x"}`+"\n", forceJSON, failingAt, textAt)
		for _, err := range []error{err1, err2} {
			if err != boom {
				t.Errorf("forceJSON=%v: err = %v, want the callback error unchanged", forceJSON, err)
			}
		}
		if textCalls != 0 {
			t.Errorf("forceJSON=%v: a callback error re-ran the line as text", forceJSON)
		}
	}

	// Parse errors keep their existing behavior.
	for _, run := range []func() (string, error){
		func() (string, error) { return TransformLines("{not json\n", false, parsing, text) },
		func() (string, error) { return TransformLinesAt("{not json\n", false, parsingAt, textAt) },
	} {
		out, err := run()
		if err != nil || out != "T[{not json]\n" {
			t.Errorf("logs fallback = %q, %v; want %q", out, err, "T[{not json]\n")
		}
	}
	for _, run := range []func() (string, error){
		func() (string, error) { return TransformLines("{not json\n", true, parsing, text) },
		func() (string, error) { return TransformLinesAt("{not json\n", true, parsingAt, textAt) },
	} {
		if _, err := run(); err == nil || !strings.HasPrefix(err.Error(), "ndjson line is not valid JSON: parse json content: ") {
			t.Errorf("ndjson parse err = %v, want the existing prefix", err)
		}
	}
}
