package presidiocompat

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func postJSON(t *testing.T, h http.Handler, path string, body any) (int, engineResultJSON, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	rec := serve(t, h, http.MethodPost, path, string(raw))
	var out engineResultJSON
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body.String())
		}
	}
	return rec.Code, out, rec.Body.String()
}

// Gateway flow: /analyze output into /anonymize, then an encrypt / decrypt
// round trip on multibyte text.
func TestAnalyzeAnonymizeDeanonymizeRoundTrip(t *testing.T) {
	h := New(realDeps())
	text := "Grüße von Müller (王小明) 👍🏽: jane@example.com, IBAN DE25 1002 0030 0123 4567 89."
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":`+string(jsonString(text))+`,"language":"de"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("analyze: %d %s", rec.Code, rec.Body.String())
	}
	var analyzerResults []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &analyzerResults); err != nil || len(analyzerResults) == 0 {
		t.Fatalf("analyze results %s: %v", rec.Body.String(), err)
	}
	const key = "anonde-test-key-for-aes-256-ok!!"
	status, anon, body := postJSON(t, h, "/anonymize", map[string]any{
		"text": text, "analyzer_results": analyzerResults,
		"anonymizers": map[string]any{"DEFAULT": map[string]any{"type": "encrypt", "key": key}},
	})
	if status != http.StatusOK {
		t.Fatalf("anonymize: %d %s", status, body)
	}
	for _, leaked := range []string{"jane@example.com", "DE25 1002"} {
		if strings.Contains(anon.Text, leaked) {
			t.Errorf("anonymized text still contains %q: %s", leaked, anon.Text)
		}
	}
	status, deanon, body := postJSON(t, h, "/deanonymize", map[string]any{
		"text": anon.Text, "anonymizer_results": anon.Items,
		"deanonymizers": map[string]any{"DEFAULT": map[string]any{"type": "decrypt", "key": key}},
	})
	if status != http.StatusOK {
		t.Fatalf("deanonymize: %d %s", status, body)
	}
	if deanon.Text != text {
		t.Errorf("round trip\n got %q\nwant %q", deanon.Text, text)
	}
}

// A weak match inside an e-mail address (IT_DRIVER_LICENSE on the local part)
// does not split it, so DEFAULT keep with EMAIL_ADDRESS replaced shows nothing
// of the address.
func TestAnalyzeAnonymizeWeakMatchInEmail(t *testing.T) {
	h := New(realDeps())
	text := "mail tabonkoung@tutanota.com"
	rec := serve(t, h, http.MethodPost, "/analyze", `{"text":`+string(jsonString(text))+`,"language":"en"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("analyze: %d %s", rec.Code, rec.Body.String())
	}
	var analyzerResults []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &analyzerResults); err != nil {
		t.Fatal(err)
	}
	status, anon, body := postJSON(t, h, "/anonymize", map[string]any{
		"text": text, "analyzer_results": analyzerResults,
		"anonymizers": map[string]any{
			"DEFAULT":       map[string]any{"type": "keep"},
			"EMAIL_ADDRESS": map[string]any{"type": "replace"},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("anonymize: %d %s", status, body)
	}
	if anon.Text != "mail <EMAIL_ADDRESS>" {
		t.Errorf("got %q, want %q", anon.Text, "mail <EMAIL_ADDRESS>")
	}
}

// Without a salt, hash uses a random salt per entity, as Presidio does.
func TestHashWithoutSaltIsRandomised(t *testing.T) {
	h := New(Deps{})
	req := map[string]any{
		"text":             "Müller",
		"anonymizers":      map[string]any{"DEFAULT": map[string]any{"type": "hash"}},
		"analyzer_results": []any{map[string]any{"start": 0, "end": 6, "score": 1, "entity_type": "PERSON"}},
	}
	_, a, _ := postJSON(t, h, "/anonymize", req)
	_, b, _ := postJSON(t, h, "/anonymize", req)
	if a.Text == b.Text || len(a.Text) != 64 {
		t.Errorf("unsalted hashes %q / %q: want two different 64-hex-char digests", a.Text, b.Text)
	}
}

func TestOperatorAliasLookup(t *testing.T) {
	h := New(Deps{})
	text := "id 46279312581 plz 10115"
	results := []any{
		map[string]any{"start": 3, "end": 14, "score": 1, "entity_type": "DE_STEUER_ID"},
		map[string]any{"start": 19, "end": 24, "score": 1, "entity_type": "POSTAL_CODE"},
	}
	_, out, body := postJSON(t, h, "/anonymize", map[string]any{
		"text": text, "analyzer_results": results,
		"anonymizers": map[string]any{
			"DE_TAX_ID":   map[string]any{"type": "replace", "new_value": "[TAX]"},
			"UK_POSTCODE": map[string]any{"type": "replace", "new_value": "[PC]"},
		},
	})
	if out.Text != "id [TAX] plz [PC]" {
		t.Errorf("alias operators: %s", body)
	}
	// Two Presidio postcode keys: ambiguous, so DEFAULT.
	_, out, body = postJSON(t, h, "/anonymize", map[string]any{
		"text": text, "analyzer_results": results,
		"anonymizers": map[string]any{
			"UK_POSTCODE":    map[string]any{"type": "replace", "new_value": "[UK]"},
			"CA_POSTAL_CODE": map[string]any{"type": "replace", "new_value": "[CA]"},
		},
	})
	if out.Text != "id <DE_STEUER_ID> plz <POSTAL_CODE>" {
		t.Errorf("ambiguous alias: %s", body)
	}
}

func TestAnonymizeRejects(t *testing.T) {
	h := New(Deps{})
	one := []any{map[string]any{"start": 0, "end": 1, "score": 1, "entity_type": "A"}}
	for name, c := range map[string]struct {
		body   any
		status int
	}{
		"array body":         {[]any{1}, http.StatusBadRequest},
		"text not string":    {map[string]any{"text": 5, "analyzer_results": one}, http.StatusUnprocessableEntity},
		"results not array":  {map[string]any{"text": "a", "analyzer_results": "x"}, http.StatusUnprocessableEntity},
		"float start":        {map[string]any{"text": "ab", "analyzer_results": []any{map[string]any{"start": 0.5, "end": 1, "score": 1, "entity_type": "A"}}}, http.StatusUnprocessableEntity},
		"negative start":     {map[string]any{"text": "ab", "analyzer_results": []any{map[string]any{"start": -1, "end": 1, "score": 1, "entity_type": "A"}}}, http.StatusUnprocessableEntity},
		"no entity_type":     {map[string]any{"text": "ab", "analyzer_results": []any{map[string]any{"start": 0, "end": 1, "score": 1}}}, http.StatusUnprocessableEntity},
		"mask no char":       {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"type": "mask", "chars_to_mask": 1}}}, http.StatusUnprocessableEntity},
		"no operator type":   {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"new_value": "x"}}}, http.StatusUnprocessableEntity},
		"decrypt in anon":    {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"type": "decrypt", "key": "anonde-test-k16!"}}}, http.StatusUnprocessableEntity},
		"replace non-string": {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"type": "replace", "new_value": 5}}}, http.StatusUnprocessableEntity},
		"empty salt":         {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"type": "hash", "salt": ""}}}, http.StatusUnprocessableEntity},
		"multibyte key 17B":  {map[string]any{"text": "ab", "analyzer_results": one, "anonymizers": map[string]any{"A": map[string]any{"type": "encrypt", "key": "anonde-test-k16é"}}}, http.StatusUnprocessableEntity},
	} {
		status, _, body := postJSON(t, h, "/anonymize", c.body)
		if status != c.status {
			t.Errorf("%s: status %d, want %d (%s)", name, status, c.status, body)
		}
	}
	status, _, body := postJSON(t, h, "/deanonymize", map[string]any{
		"text": "ab", "anonymizer_results": one,
		"deanonymizers": map[string]any{"DEFAULT": map[string]any{"type": "replace"}},
	})
	if status != http.StatusUnprocessableEntity {
		t.Errorf("replace as deanonymizer: %d %s", status, body)
	}
}

// Overlapping results of different types: the shared text is replaced once.
func TestAnonymizeOverlapLeavesNoFragment(t *testing.T) {
	h := New(Deps{})
	text := "Kontakt: Erika Musterfrau-0301234567 Ende"
	start := len([]rune("Kontakt: "))
	_, out, body := postJSON(t, h, "/anonymize", map[string]any{
		"text": text,
		"analyzer_results": []any{
			map[string]any{"start": start, "end": start + 16, "score": 0.9, "entity_type": "PERSON"},
			map[string]any{"start": start + 10, "end": start + 27, "score": 0.8, "entity_type": "PHONE_NUMBER"},
		},
	})
	for _, frag := range []string{"Erika", "Musterfrau", "0301234567"} {
		if strings.Contains(out.Text, frag) {
			t.Errorf("fragment %q survived: %s", frag, body)
		}
	}
}
