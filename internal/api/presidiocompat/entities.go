package presidiocompat

import (
	"net/http"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// presidioAliases maps a Presidio entity name to the anonde entity types
// that cover it, where the two differ. A request may name either side.
//
//   - Address-family entities use anonde's generic POSTAL_CODE: Presidio's
//     UK_POSTCODE, CA_POSTAL_CODE and DE_PLZ all land there.
//   - Presidio's DE_TAX_ID is anonde's DE_STEUER_ID (the 11-digit
//     Steuer-Identifikationsnummer), in both directions.
var presidioAliases = map[string][]string{
	"UK_POSTCODE":    {"POSTAL_CODE"},
	"CA_POSTAL_CODE": {"POSTAL_CODE"},
	"DE_PLZ":         {"POSTAL_CODE"},
	"DE_TAX_ID":      {"DE_STEUER_ID"},
	"DE_STEUER_ID":   {"DE_TAX_ID"},
}

// expandEntities resolves the request's entities. want holds every
// requested name, upper-cased, plus the anonde types its aliases cover;
// nil when the request named none (all entities). reportAs maps an
// entity type a result may carry to the requested names, in request
// order, it is reported under: a client that asked for DE_TAX_ID gets
// DE_TAX_ID back, so its per-entity rules (a gateway's BLOCK list) see
// the name they were written for. A type several requested names cover
// (POSTAL_CODE for UK_POSTCODE and DE_PLZ) is reported once per name.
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
		e = strings.ToUpper(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		add(e, e)
		for _, a := range presidioAliases[e] {
			add(a, e)
		}
	}
	return want, reportAs
}

// operatorAliasKeys lists the operator-map keys that may configure the
// operator for an anonde entity type when the map has no key for the type
// itself: a client configured for Presidio names its operators by
// Presidio's entity names.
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

// normalizeLanguage maps a request language to the code anonde's
// recognizers are registered under: lower case, primary subtag only
// ("en-US" -> "en").
func normalizeLanguage(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, "-_"); i > 0 {
		lang = lang[:i]
	}
	return lang
}

// isModelBackedName reports whether a recognizer runs a neural model,
// by the naming convention the analyzer itself relies on: model-backed
// recognizers end in "NERRecognizer", and the GLiNER pool / ensemble
// wrappers whose names do not are all "GLiNER…".
func isModelBackedName(name string) bool {
	return strings.HasSuffix(name, "NERRecognizer") || strings.HasPrefix(name, "GLiNER")
}

// recognizersFor returns the live recognizers that serve language (all
// of them when language is empty), without the model-backed ones when
// the server runs compat requests with NER off.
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

// handleRecognizers answers the recognizer names serving ?language=
// (every language when absent), deduplicated, in registry order.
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

// handleSupportedEntities answers the entity types the recognizers
// serving ?language= can emit, sorted. Names are anonde's; the Presidio
// aliases in presidioAliases are accepted on input but not listed here.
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

// anonymizerNames / deanonymizerNames are the operators this surface
// implements. Presidio also lists "custom" (a Python lambda, not
// expressible over REST, and refused by Presidio's own server) and, when
// its Azure extra is installed, "surrogate_ahds" (a cloud call); neither
// is offered here.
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
