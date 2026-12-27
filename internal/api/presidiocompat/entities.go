package presidiocompat

import (
	"net/http"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// presidioAliases maps Presidio entity names to the anonde types that cover
// them; a request may name either side. UK_POSTCODE, CA_POSTAL_CODE and
// DE_PLZ map to POSTAL_CODE; DE_TAX_ID and DE_STEUER_ID map to each other.
var presidioAliases = map[string][]string{
	"UK_POSTCODE":    {"POSTAL_CODE"},
	"CA_POSTAL_CODE": {"POSTAL_CODE"},
	"DE_PLZ":         {"POSTAL_CODE"},
	"DE_TAX_ID":      {"DE_STEUER_ID"},
	"DE_STEUER_ID":   {"DE_TAX_ID"},
}

// expandEntities resolves the request's entities. want is every requested
// name upper-cased plus the anonde types its aliases cover (nil: all).
// reportAs maps a result's type to the requested names it is reported under,
// so a client that asked for DE_TAX_ID gets DE_TAX_ID back; a type covered by
// several names is reported once per name.
func expandEntities(requested []string) (want map[string]bool, reportAs map[string][]string) {
	if len(requested) == 0 {
		return nil, nil
	}
	want = make(map[string]bool, len(requested)*2)
	reportAs = make(map[string][]string, len(requested)*2)
	add := func(entityType, name string) {
		want[entityType] = true
		for _, n := range reportAs[entityType] {
			if n == name {
				return
			}
		}
		reportAs[entityType] = append(reportAs[entityType], name)
	}
	for _, e := range requested {
		name := strings.TrimSpace(e)
		key := strings.ToUpper(name)
		if key == "" {
			continue
		}
		add(key, name)
		for _, a := range presidioAliases[key] {
			add(a, name)
		}
	}
	return want, reportAs
}

// servesAny reports whether a recognizer for language serves one of want.
// True when the server lists no recognizers, so nothing can be checked.
func (s *server) servesAny(language string, want map[string]bool) bool {
	if len(s.deps.Recognizers()) == 0 {
		return true
	}
	for _, rec := range s.recognizersFor(language) {
		for _, e := range rec.SupportedEntities() {
			if want[strings.ToUpper(e)] {
				return true
			}
		}
	}
	return false
}

// operatorAliasKeys lists the operator-map keys that may configure an entity
// type when the map has no key for the type itself (Presidio's names).
func operatorAliasKeys(entityType string) []string {
	var keys []string
	for presidioName, targets := range presidioAliases {
		for _, t := range targets {
			if t == entityType {
				keys = append(keys, presidioName)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// normalizeLanguage maps a request language to the registered code: lower
// case, primary subtag only ("en-US" -> "en").
func normalizeLanguage(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	return lang
}

// isModelBackedName reports whether a recognizer runs a neural model, by the
// analyzer's naming convention: "...NERRecognizer" or "GLiNER...".
func isModelBackedName(name string) bool {
	return strings.HasSuffix(name, "NERRecognizer") || strings.HasPrefix(name, "GLiNER")
}

// recognizersFor returns the live recognizers serving language (all when
// empty), minus model-backed ones when NER is off.
func (s *server) recognizersFor(language string) []analyzer.EntityRecognizer {
	var out []analyzer.EntityRecognizer
	for _, rec := range s.deps.Recognizers() {
		if rec == nil {
			continue
		}
		if s.deps.DisableNER && isModelBackedName(rec.Name()) {
			continue
		}
		if language != "" && !servesLanguage(rec, language) {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func servesLanguage(rec analyzer.EntityRecognizer, language string) bool {
	for _, l := range rec.SupportedLanguages() {
		if l == language || l == "*" {
			return true
		}
	}
	return false
}

// handleRecognizers answers recognizer names serving ?language=, deduplicated.
func (s *server) handleRecognizers(w http.ResponseWriter, r *http.Request) {
	lang := normalizeLanguage(r.URL.Query().Get("language"))
	seen := map[string]bool{}
	names := []string{}
	for _, rec := range s.recognizersFor(lang) {
		n := rec.Name()
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	writeJSON(w, http.StatusOK, names)
}

// handleSupportedEntities answers the sorted entity types ?language=
// recognizers can emit, under anonde's names (aliases are input-only).
func (s *server) handleSupportedEntities(w http.ResponseWriter, r *http.Request) {
	lang := normalizeLanguage(r.URL.Query().Get("language"))
	seen := map[string]bool{}
	ents := []string{}
	for _, rec := range s.recognizersFor(lang) {
		for _, e := range rec.SupportedEntities() {
			if e != "" && !seen[e] {
				seen[e] = true
				ents = append(ents, e)
			}
		}
	}
	sort.Strings(ents)
	writeJSON(w, http.StatusOK, ents)
}

// anonymizerNames / deanonymizerNames are the operators offered. Presidio
// also lists "custom" (a Python lambda, refused by its own server) and
// "surrogate_ahds" (a cloud call); neither is offered here.
var (
	anonymizerNames   = []string{"encrypt", "hash", "keep", "mask", "redact", "replace"}
	deanonymizerNames = []string{"decrypt", "deanonymize_keep"}
)

func (s *server) handleAnonymizers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, anonymizerNames)
}

func (s *server) handleDeanonymizers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, deanonymizerNames)
}
