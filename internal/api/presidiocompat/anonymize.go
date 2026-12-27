package presidiocompat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// piiEntity is one span in code points; score is required on /anonymize and
// optional on /deanonymize.
type piiEntity struct {
	start, end int
	entityType string
	score      *float64
}

type itemJSON struct {
	Start      int      `json:"start"`
	End        int      `json:"end"`
	EntityType string   `json:"entity_type"`
	Text       string   `json:"text"`
	Operator   string   `json:"operator"`
	Score      *float64 `json:"score"`
}

type engineResultJSON struct {
	Text  string     `json:"text"`
	Items []itemJSON `json:"items"`
}

// handleAnonymize is Presidio's POST /anonymize: operators over the given
// results after merge_similar_or_contained and merging same-type results
// separated only by spaces.
func (s *server) handleAnonymize(w http.ResponseWriter, r *http.Request) {
	span := s.deps.Metrics.Request("presidio_anonymize")
	status := "error"
	defer func() { span.Done(status) }()

	body, aerr := decodeObject(r)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	text, aerr := optionalText(body)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	span.BytesIn(len(text))
	ops, aerr := s.operatorsField(body, "anonymizers", anonymizeOps)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	if ops["DEFAULT"] == nil {
		ops["DEFAULT"], _ = newReplace(params{})
	}
	if raw, ok := body["analyzer_results"]; !ok || isJSONNull(raw) {
		writeError(w, http.StatusUnprocessableEntity, "Invalid input, request must contain analyzer results")
		return
	}
	entities, aerr := parseEntities(body["analyzer_results"], "analyzer_results", true)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}

	entities = resolveConflicts(entities)
	entities = mergeSpaceSeparated(text, entities)
	sort.SliceStable(entities, func(i, j int) bool {
		a, b := entities[i], entities[j]
		if a.start != b.start {
			return a.start > b.start
		}
		return a.end > b.end
	})
	res, aerr := operate(text, entities, ops)
	if aerr != nil {
		if aerr.status >= 500 {
			s.logFailure(r, "/anonymize", aerr)
		}
		writeError(w, aerr.status, aerr.msg)
		return
	}
	span.BytesOut(writeJSON(w, http.StatusOK, res))
	status = "ok"
}

// handleDeanonymize is Presidio's POST /deanonymize (decrypt, deanonymize_keep).
func (s *server) handleDeanonymize(w http.ResponseWriter, r *http.Request) {
	span := s.deps.Metrics.Request("presidio_deanonymize")
	status := "error"
	defer func() { span.Done(status) }()

	body, aerr := decodeObject(r)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	text, aerr := optionalText(body)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	span.BytesIn(len(text))
	ops, aerr := s.operatorsField(body, "deanonymizers", deanonymizeOps)
	if aerr != nil {
		writeError(w, aerr.status, aerr.msg)
		return
	}
	var entities []piiEntity
	if raw, ok := body["anonymizer_results"]; ok && !isJSONNull(raw) {
		entities, aerr = parseEntities(raw, "anonymizer_results", false)
		if aerr != nil {
			writeError(w, aerr.status, aerr.msg)
			return
		}
	}
	// Presidio sorts by start descending only; stable, so equal starts keep
	// request order.
	sort.SliceStable(entities, func(i, j int) bool { return entities[i].start > entities[j].start })
	res, aerr := operate(text, entities, ops)
	if aerr != nil {
		if aerr.status >= 500 {
			s.logFailure(r, "/deanonymize", aerr)
		}
		writeError(w, aerr.status, aerr.msg)
		return
	}
	span.BytesOut(writeJSON(w, http.StatusOK, res))
	status = "ok"
}

// decodeObject decodes a non-empty JSON object; Presidio answers 400 otherwise.
func decodeObject(r *http.Request) (map[string]json.RawMessage, *apiError) {
	var body map[string]json.RawMessage
	if aerr := decodeBody(r, &body, http.StatusBadRequest); aerr != nil {
		return nil, aerr
	}
	if len(body) == 0 {
		return nil, newAPIError(http.StatusBadRequest, "Invalid request json")
	}
	return body, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// optionalText reads "text", default "" as in Presidio.
func optionalText(body map[string]json.RawMessage) (string, *apiError) {
	raw, ok := body["text"]
	if !ok {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil || isJSONNull(raw) {
		return "", newAPIError(http.StatusUnprocessableEntity, "Invalid input, text must be a string")
	}
	return text, nil
}

func (s *server) operatorsField(body map[string]json.RawMessage, field string, kind opKind) (opSet, *apiError) {
	raw, ok := body[field]
	if !ok || isJSONNull(raw) {
		return opSet{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, newAPIError(http.StatusUnprocessableEntity, fmt.Sprintf("Invalid input, %s must be an object", field))
	}
	return s.parseOperators(m, kind)
}

// parseEntities validates entries with Presidio's checks and messages. Extra
// keys are ignored so /analyze output can be passed straight in.
func parseEntities(raw json.RawMessage, field string, requireScore bool) ([]piiEntity, *apiError) {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, newAPIError(http.StatusUnprocessableEntity, fmt.Sprintf("Invalid input, %s must be an array of objects", field))
	}
	out := make([]piiEntity, 0, len(items))
	for _, it := range items {
		var e piiEntity
		var aerr *apiError
		if e.start, aerr = intField(it, "start"); aerr != nil {
			return nil, aerr
		}
		if e.end, aerr = intField(it, "end"); aerr != nil {
			return nil, aerr
		}
		if raw, ok := it["entity_type"]; ok && !isJSONNull(raw) {
			if err := json.Unmarshal(raw, &e.entityType); err != nil {
				return nil, badTypeParam("entity_type", "string")
			}
		}
		if e.entityType == "" {
			return nil, newAPIError(http.StatusUnprocessableEntity, "Invalid input, result must contain entity_type")
		}
		if e.start < 0 || e.end < 0 {
			return nil, newAPIError(http.StatusUnprocessableEntity, "Invalid input, result start and end must be positive")
		}
		if e.start > e.end {
			return nil, newAPIError(http.StatusUnprocessableEntity, fmt.Sprintf("Invalid input, start index '%d' must be smaller than end index '%d'", e.start, e.end))
		}
		if raw, ok := it["score"]; ok && !isJSONNull(raw) {
			var sc float64
			if err := json.Unmarshal(raw, &sc); err != nil {
				return nil, badTypeParam("score", "number")
			}
			e.score = &sc
		} else if requireScore {
			return nil, newAPIError(http.StatusUnprocessableEntity, "Invalid input, analyzer result must contain score")
		}
		out = append(out, e)
	}
	return out, nil
}

func intField(it map[string]json.RawMessage, key string) (int, *apiError) {
	raw, ok := it[key]
	if !ok || isJSONNull(raw) {
		return 0, newAPIError(http.StatusUnprocessableEntity, "Invalid input, result must contain "+key)
	}
	var num json.Number
	if err := json.Unmarshal(raw, &num); err != nil {
		return 0, badTypeParam(key, "number")
	}
	n, err := strconv.Atoi(num.String())
	if err != nil {
		return 0, badTypeParam(key, "number")
	}
	return n, nil
}

// resolveConflicts is Presidio's merge_similar_or_contained: same-type
// intersecting results merge into their union, then results contained in
// another are dropped (equal spans: highest score, later on a tie).
// Overlapping different types both stay; operate replaces them once.
func resolveConflicts(in []piiEntity) []piiEntity {
	if len(in) == 0 {
		return in
	}
	ents := append([]piiEntity(nil), in...)
	sort.SliceStable(ents, func(i, j int) bool {
		if ents[i].start != ents[j].start {
			return ents[i].start < ents[j].start
		}
		return ents[i].end < ents[j].end
	})
	ents = mergeSameType(ents)
	return removeContained(ents)
}

// intersects is Presidio's RecognizerResult.intersects: overlap length, 0 if
// disjoint or touching.
func intersects(a, b piiEntity) int {
	if a.end < b.start || b.end < a.start {
		return 0
	}
	return min(a.end, b.end) - max(a.start, b.start)
}

func maxScore(a, b *float64) *float64 {
	if a == nil {
		return b
	}
	if b == nil || *a >= *b {
		return a
	}
	return b
}

// mergeSameType is Presidio's _merge_same_entity_type_intersections; a merged
// result takes the position of the last input it absorbed.
func mergeSameType(ents []piiEntity) []piiEntity {
	type positioned struct {
		pos int
		e   piiEntity
	}
	var typeOrder []string
	byType := map[string][]positioned{}
	for i, e := range ents {
		if _, ok := byType[e.entityType]; !ok {
			typeOrder = append(typeOrder, e.entityType)
		}
		byType[e.entityType] = append(byType[e.entityType], positioned{i, e})
	}
	var kept []positioned
	for _, t := range typeOrder {
		group := byType[t]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].e.start != group[j].e.start {
				return group[i].e.start < group[j].e.start
			}
			return group[i].e.end < group[j].e.end
		})
		cur := group[0]
		for _, next := range group[1:] {
			if intersects(cur.e, next.e) == 0 {
				kept = append(kept, cur)
				cur = next
				continue
			}
			cur.e.start = min(cur.e.start, next.e.start)
			cur.e.end = max(cur.e.end, next.e.end)
			cur.e.score = maxScore(cur.e.score, next.e.score)
			cur.pos = max(cur.pos, next.pos)
		}
		kept = append(kept, cur)
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].pos < kept[j].pos })
	out := make([]piiEntity, len(kept))
	for i, k := range kept {
		out[i] = k.e
	}
	return out
}

// removeContained is Presidio's _remove_contained_results.
func removeContained(ents []piiEntity) []piiEntity {
	order := make([]int, len(ents))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ea, eb := ents[order[a]], ents[order[b]]
		if ea.start != eb.start {
			return ea.start < eb.start
		}
		return ea.end > eb.end
	})
	scoreOf := func(i int) float64 {
		if ents[i].score == nil {
			return 0
		}
		return *ents[i].score
	}
	dropped := make([]bool, len(ents))
	largestEnd, seen := 0, false
	for gs := 0; gs < len(order); {
		first := ents[order[gs]]
		ge := gs
		for ge < len(order) && ents[order[ge]].start == first.start && ents[order[ge]].end == first.end {
			ge++
		}
		group := order[gs:ge]
		if seen && largestEnd >= first.end {
			for _, i := range group {
				dropped[i] = true
			}
		} else {
			survivor := group[0]
			for _, i := range group[1:] {
				// max by (score, index): the later index wins a tie.
				if scoreOf(i) > scoreOf(survivor) || (scoreOf(i) == scoreOf(survivor) && i > survivor) {
					survivor = i
				}
			}
			for _, i := range group {
				if i != survivor {
					dropped[i] = true
				}
			}
		}
		if !seen || first.end > largestEnd {
			largestEnd, seen = first.end, true
		}
		gs = ge
	}
	out := ents[:0:0]
	for i, e := range ents {
		if !dropped[i] {
			out = append(out, e)
		}
	}
	return out
}

// mergeSpaceSeparated is Presidio's _merge_entities_with_spaces_between, with
// the upstream fix of sorting first so a merge never spans a result between.
func mergeSpaceSeparated(text string, ents []piiEntity) []piiEntity {
	if len(ents) < 2 {
		return ents
	}
	sorted := append([]piiEntity(nil), ents...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].start != sorted[j].start {
			return sorted[i].start < sorted[j].start
		}
		return sorted[i].end < sorted[j].end
	})
	offs := make([]int, 0, 2*len(sorted))
	for _, e := range sorted {
		offs = append(offs, e.start, e.end)
	}
	byteOffs := runeToByteOffsets(text, offs)
	var merged []piiEntity
	for i, e := range sorted {
		if i > 0 {
			prev := merged[len(merged)-1]
			prevEndByte := byteOffs[2*(i-1)+1]
			startByte := byteOffs[2*i]
			if prev.entityType == e.entityType && prevEndByte < startByte && onlySpaces(text[prevEndByte:startByte]) {
				merged = merged[:len(merged)-1]
				e.start = prev.start
			}
		}
		merged = append(merged, e)
	}
	return merged
}

// onlySpaces matches Python's re.search(r"^( )+$", gap): one or more
// spaces, where $ also matches before one final newline.
func onlySpaces(gap string) bool {
	gap = strings.TrimSuffix(gap, "\n")
	return gap != "" && strings.Trim(gap, " ") == ""
}

// operate is Presidio's EngineBase._operate. ents must be in processing order
// (end of text first). A span overlapping an already replaced one is cut at
// that replacement's start, so overlapping text is replaced once and never
// left in clear.
func operate(text string, ents []piiEntity, ops opSet) (engineResultJSON, *apiError) {
	textLen := utf8.RuneCountInString(text)
	for _, e := range ents {
		if textLen < e.start || e.end > textLen {
			return engineResultJSON{}, newAPIError(http.StatusUnprocessableEntity, fmt.Sprintf(
				"Invalid analyzer result, start: %d and end: %d, while text length is only %d.", e.start, e.end, textLen))
		}
	}
	offs := make([]int, 0, 2*len(ents))
	for _, e := range ents {
		offs = append(offs, e.start, e.end)
	}
	byteOffs := runeToByteOffsets(text, offs)

	type pending struct {
		fromEnd int // code points from the end of the output text
		text    string
		e       piiEntity
		op      string
	}
	items := make([]pending, 0, len(ents))
	var tail []string // replacement pieces, last piece first
	tailRunes := 0
	last := len(text) // byte offset in text where the replaced tail begins
	for i, e := range ents {
		op := ops.lookup(e.entityType)
		if op == nil {
			return engineResultJSON{}, newAPIError(http.StatusUnprocessableEntity, fmt.Sprintf(
				"Invalid input, no operator configured for entity type %s and no DEFAULT", e.entityType))
		}
		bs, be := byteOffs[2*i], byteOffs[2*i+1]
		changed, aerr := op.apply(text[bs:be], e.entityType)
		if aerr != nil {
			return engineResultJSON{}, aerr
		}
		cut := min(be, last)
		if cut < bs {
			// Cannot happen in processing order; guard the slice anyway.
			cut = bs
		}
		between := text[cut:last]
		tail = append(tail, between, changed)
		tailRunes += utf8.RuneCountInString(between) + utf8.RuneCountInString(changed)
		last = bs
		items = append(items, pending{fromEnd: tailRunes, text: changed, e: e, op: op.name})
	}
	var b strings.Builder
	b.Grow(last + len(text))
	b.WriteString(text[:last])
	for i := len(tail) - 1; i >= 0; i-- {
		b.WriteString(tail[i])
	}
	out := engineResultJSON{Text: b.String(), Items: make([]itemJSON, 0, len(items))}
	outLen := utf8.RuneCountInString(text[:last]) + tailRunes
	for _, it := range items {
		start := outLen - it.fromEnd
		out.Items = append(out.Items, itemJSON{
			Start:      start,
			End:        start + utf8.RuneCountInString(it.text),
			EntityType: it.e.entityType,
			Text:       it.text,
			Operator:   it.op,
			Score:      it.e.score,
		})
	}
	return out, nil
}
