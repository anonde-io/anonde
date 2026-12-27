package recognizers

import (
	"context"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Layout per RFC 9562 §4 (obsoletes RFC 4122): 32 hex digits as 8-4-4-4-12,
// case-insensitive.
//
//   - Variant (§4.1): first digit of the fourth group must be 8, 9, a or b
//     (binary 10xx); other variants are rejected.
//   - Version (§4.2): first digit of the third group, 1 to 8. 0 and f appear
//     only in the Nil and Max UUIDs (§5.9, §5.10), which are sentinels.
//
// Independent implementation; scope follows Presidio's uuid_recognizer.py (MIT).
//
// Deliberate differences from Presidio:
//
//   - Boundaries are "not an ASCII letter or digit", not \b, so file_<uuid>
//     and pvc-<uuid> still match.
//   - No context words, so the score is a fixed constant (see genUUIDScore).
//   - The hyphenless 32-hex form is not detected: it looks like an MD5 digest
//     and has no version or variant to validate.

// genUUIDScore is the fixed score of every UUID finding: 0.30, the server's
// default threshold.
//
// A UUID often sits inside or next to a URL, email, SECRET or GLiNER span, and
// the server leaves UUIDs verbatim by default, so it must never take their
// bytes. RemoveConflicts never lets a UUID displace an overlapping finding and
// gives it only uncovered bytes; the score is a second guard, since at the
// threshold every other passing span scores at least as much (GLiNER's
// per-class floors: ID and ORGANIZATION 0.30, PERSON 0.22).
//
// Limit: a threshold above 0.30 yields no UUIDs.
//
// A higher-scoring pattern sub-span inside a UUID (IN_PASSPORT 0.5,
// US_DRIVER_LICENSE 0.6, IN_AADHAAR 1.0, a PHONE_NUMBER starting on a "+02"
// offset) takes its own bytes and the UUID covers the rest;
// TestUUIDEngine_NoCoverageLoss pins that.
const genUUIDScore = 0.30

// genUUIDCandidateRE finds 8-4-4-4-12 hex groups. Boundaries, version and
// variant are checked in code (RE2 has no lookaround).
var genUUIDCandidateRE = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)

// genUUIDNil is the Nil UUID (RFC 9562 §5.9).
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
		// A letter or digit on either side means a longer token.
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

// genValidUUID reports whether u has an RFC version (1-8) and variant (10xx)
// and is not the Nil UUID.
func genValidUUID(u string) bool {
	if len(u) != 36 || strings.EqualFold(u, genUUIDNil) {
		return false
	}
	// Index 14 is the version digit, 19 the variant digit.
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
