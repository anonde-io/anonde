package recognizers

import (
	"context"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// UUIDRecognizer layout, per the specs (not per any implementation):
//
//   - RFC 9562 §4 (which obsoletes RFC 4122): the string form is 32 hex
//     digits in five hyphen-separated groups, 8-4-4-4-12, case-insensitive
//     on input.
//   - RFC 9562 §4.1 / RFC 4122 §4.1.1: the variant is the high bits of
//     octet 8, the first hex digit of the fourth group. The RFC variant is
//     binary 10xx, so that digit is 8, 9, a or b. 0-7 (NCS), c-d (Microsoft)
//     and e-f (reserved) are other variants and are rejected.
//   - RFC 9562 §4.2 / RFC 4122 §4.1.3: the version is the high nibble of
//     octet 6, the first hex digit of the third group. Versions 1-5 come
//     from RFC 4122, 6-8 from RFC 9562. 0 and f only appear in the Nil and
//     Max UUIDs (RFC 9562 §5.9, §5.10), which are sentinels, not
//     identifiers.
//
// Reference for scope and edge cases: Presidio
// presidio-analyzer/presidio_analyzer/predefined_recognizers/generic/uuid_recognizer.py
// (MIT). This is an independent implementation; no regex or vector is
// copied from it.
//
// What anonde does differently from Presidio, on purpose:
//
//   - Boundaries are "not an ASCII letter or digit", not \b, so a UUID
//     glued to an underscore (file_<uuid>.log, req_<uuid>) is still found.
//     A hyphen is a boundary too, so pvc-<uuid> and <uuid>-backup match.
//   - No context words, so no context boost. The score is a fixed constant;
//     see genUUIDScore for why.
//   - The 32-hex form without hyphens is not detected: it is the same shape
//     as an MD5 digest and has no version/variant structure to validate.

// genUUIDScore is the fixed score of every UUID finding: 0.30, the server's
// default threshold (the threshold filter keeps scores >= the threshold).
//
// RemoveConflicts keeps the higher score when spans overlap and drops the
// loser whole; on an exact tie the span sorted first (earlier start, then
// longer) stays. A UUID often sits inside or next to another finding: a URL
// (URLRecognizer, 0.6), an email local part (1.0), a SECRET value, a model
// span (GLiNER URL / ID / PERSON). If the UUID outscored such a span it would
// replace it and leave the rest of it in clear text, a leak the engine did not
// have before this recognizer existed. At the threshold itself, every other
// span that passes the threshold scores at least as much, so the UUID never
// replaces one; it only covers bytes nothing else claims. That includes
// GLiNER's per-class floors (ID and ORGANIZATION 0.30, PERSON 0.22), which a
// higher score would not clear.
//
// Limits: a caller whose threshold is above 0.30 gets no UUID findings, and
// with a threshold below 0.30 (the library default is 0) a UUID can still
// replace a lower-scored span that overlaps it. A rule in RemoveConflicts
// that never lets a UUID span evict an overlapping finding would close both;
// the score cannot.
//
// The cost: a pattern sub-span that fires inside a UUID with a higher score
// (IN_PASSPORT / IN_VEHICLE_REGISTRATION 0.5, US_DRIVER_LICENSE 0.6, a
// boosted US_BANK_NUMBER, IN_AADHAAR 1.0, or a PHONE_NUMBER that starts on a
// "+02" timezone offset just before the UUID) evicts it, and the rest of
// that UUID stays as visible as it was before this recognizer.
// TestUUIDEngine_NoCoverageLoss pins that trade.
//
// No context words means no boost, so the score never moves and the winner
// of an overlap is decided by this constant alone. No other pattern
// recognizer emits exactly a UUID span, so there are no exact ties to flip.
const genUUIDScore = 0.30

// genUUIDCandidateRE finds 8-4-4-4-12 hex groups. Boundaries, version and
// variant are checked in code (RE2 has no lookaround).
var genUUIDCandidateRE = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)

// genUUIDNil is the Nil UUID (RFC 9562 §5.9). Its version digit (0) already
// fails the version check; it is named here so the intent is explicit.
const genUUIDNil = "00000000-0000-0000-0000-000000000000"

// genUUIDRecognizer implements analyzer.EntityRecognizer for UUID.
type genUUIDRecognizer struct{}

// NewUUIDRecognizer detects RFC 9562 / RFC 4122 UUIDs (versions 1 to 8, RFC
// variant) as entity "UUID", the entity name Presidio uses.
func NewUUIDRecognizer() *genUUIDRecognizer { return &genUUIDRecognizer{} }

func (r *genUUIDRecognizer) Name() string                 { return "UUIDRecognizer" }
func (r *genUUIDRecognizer) SupportedEntities() []string  { return []string{"UUID"} }
func (r *genUUIDRecognizer) SupportedLanguages() []string { return []string{"*"} }

func (r *genUUIDRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	if len(text) < 36 || !strings.Contains(text, "-") {
		return nil, nil
	}
	var out []analyzer.RecognizerResult
	for _, m := range genUUIDCandidateRE.FindAllStringIndex(text, -1) {
		s, e := m[0], m[1]
		// A letter or digit on either side means the hex run is part of a
		// longer token (a 9-hex first group, a 13-hex last group, a word).
		if s > 0 && genIsASCIIAlnum(text[s-1]) {
			continue
		}
		if e < len(text) && genIsASCIIAlnum(text[e]) {
			continue
		}
		if !genValidUUID(text[s:e]) {
			continue
		}
		out = append(out, analyzer.RecognizerResult{
			Start:          s,
			End:            e,
			Score:          genUUIDScore,
			EntityType:     "UUID",
			RecognizerName: "UUIDRecognizer",
		})
	}
	return out, nil
}

// genValidUUID reports whether u (an 8-4-4-4-12 hex string) carries an RFC
// version (1-8) and the RFC variant (10xx), and is not the Nil UUID.
func genValidUUID(u string) bool {
	if len(u) != 36 || strings.EqualFold(u, genUUIDNil) {
		return false
	}
	// Index 14: first digit of the third group (version nibble).
	// Index 19: first digit of the fourth group (variant bits).
	if v := u[14]; v < '1' || v > '8' {
		return false
	}
	switch u[19] {
	case '8', '9', 'a', 'b', 'A', 'B':
		return true
	}
	return false
}

// genIsASCIIAlnum reports whether b is an ASCII letter or digit.
func genIsASCIIAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
