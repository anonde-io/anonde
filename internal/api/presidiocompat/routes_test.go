package presidiocompat

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// stubRec is a registry entry for the listing routes.
type stubRec struct {
	name     string
	entities []string
	langs    []string
}

func (r stubRec) Name() string                 { return r.name }
func (r stubRec) SupportedEntities() []string  { return r.entities }
func (r stubRec) SupportedLanguages() []string { return r.langs }
func (r stubRec) Analyze(context.Context, string, []string, string) ([]analyzer.RecognizerResult, error) {
	return nil, nil
}

func stubRegistry() func() []analyzer.EntityRecognizer {
	return func() []analyzer.EntityRecognizer {
		return []analyzer.EntityRecognizer{
			stubRec{"EmailRecognizer", []string{"EMAIL_ADDRESS"}, []string{"*"}},
			stubRec{"DEPostalCodeRecognizer", []string{"POSTAL_CODE"}, []string{"de"}},
			stubRec{"USZipRecognizer", []string{"POSTAL_CODE"}, []string{"en"}},
			stubRec{"GLiNERRecognizer", []string{"PERSON", "ORGANIZATION"}, []string{"*"}},
			stubRec{"EmailRecognizer", []string{"EMAIL_ADDRESS"}, []string{"*"}}, // duplicate name
		}
	}
}

func getJSON(t *testing.T, h http.Handler, path string, dst any) {
	t.Helper()
	rec := serve(t, h, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

func TestRecognizersAndSupportedEntities(t *testing.T) {
	h := New(Deps{Recognizers: stubRegistry()})
	var names []string
	getJSON(t, h, "/recognizers?language=de", &names)
	if want := []string{"EmailRecognizer", "DEPostalCodeRecognizer", "GLiNERRecognizer"}; !reflect.DeepEqual(names, want) {
		t.Errorf("recognizers(de) = %v, want %v", names, want)
	}
	getJSON(t, h, "/recognizers", &names)
	if len(names) != 4 {
		t.Errorf("recognizers(all) = %v, want 4 unique names", names)
	}
	var ents []string
	getJSON(t, h, "/supportedentities?language=en-GB", &ents)
	if want := []string{"EMAIL_ADDRESS", "ORGANIZATION", "PERSON", "POSTAL_CODE"}; !reflect.DeepEqual(ents, want) {
		t.Errorf("supportedentities(en) = %v, want %v", ents, want)
	}

	// With NER off, model-backed recognizers are neither listed nor run.
	noNER := New(Deps{Recognizers: stubRegistry(), DisableNER: true})
	getJSON(t, noNER, "/supportedentities?language=en", &ents)
	if want := []string{"EMAIL_ADDRESS", "POSTAL_CODE"}; !reflect.DeepEqual(ents, want) {
		t.Errorf("supportedentities(en, NER off) = %v, want %v", ents, want)
	}
}

func TestOperatorListings(t *testing.T) {
	h := New(Deps{})
	var anon, deanon []string
	getJSON(t, h, "/anonymizers", &anon)
	getJSON(t, h, "/deanonymizers", &deanon)
	if want := []string{"encrypt", "hash", "keep", "mask", "redact", "replace"}; !reflect.DeepEqual(anon, want) {
		t.Errorf("anonymizers = %v", anon)
	}
	if want := []string{"decrypt", "deanonymize_keep"}; !reflect.DeepEqual(deanon, want) {
		t.Errorf("deanonymizers = %v", deanon)
	}
}

func TestHealth(t *testing.T) {
	rec := serve(t, New(Deps{}), http.MethodGet, "/health", "")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Body.Len() == 0 {
		t.Errorf("health: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if rec := serve(t, New(Deps{}), http.MethodHead, "/health", ""); rec.Code != http.StatusOK {
		t.Errorf("HEAD /health: %d", rec.Code)
	}
	starting := New(Deps{Ready: func() bool { return false }})
	rec = serve(t, starting, http.MethodGet, "/health", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("health while starting: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// Presidio answers every HTTP error as JSON {"error": …}, including the
// router's own 404 and 405.
func TestUnknownPathAndWrongMethodAreJSON(t *testing.T) {
	h := New(Deps{})
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/nope", http.StatusNotFound},
		{http.MethodPost, "/analyze/", http.StatusNotFound},
		{http.MethodGet, "/analyze", http.StatusMethodNotAllowed},
		{http.MethodPost, "/health", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/anonymize", http.StatusMethodNotAllowed},
	} {
		rec := serve(t, h, c.method, c.path, "")
		if rec.Code != c.status {
			t.Errorf("%s %s: status %d, want %d", c.method, c.path, rec.Code, c.status)
			continue
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Errorf("%s %s: body %q is not a JSON error", c.method, c.path, rec.Body.String())
		}
		if c.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") == "" {
			t.Errorf("%s %s: 405 without Allow", c.method, c.path)
		}
	}
	if rec := serve(t, h, http.MethodOptions, "/anonymize", ""); rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Allow"), "POST") {
		t.Errorf("OPTIONS /anonymize: %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestOversizeBodyIs413(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64)
		New(Deps{}).ServeHTTP(w, r)
	})
	body := `{"text":"` + strings.Repeat("a", 200) + `","analyzer_results":[]}`
	rec := serve(t, h, http.MethodPost, "/anonymize", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", rec.Code)
	}
}
