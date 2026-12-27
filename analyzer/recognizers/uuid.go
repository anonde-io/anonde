package recognizers

import (
	"context"
	"regexp"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Layout per RFC 9562 §4 (obsoletes RFC 4122): 8-4-4-4-12 hex digits.
// Variant (§4.1) is 8, 9, a or b; version (§4.2) is 1 to 8 (0 and f are the
// Nil/Max sentinels, §5.9, §5.10). Scope follows Presidio's uuid_recognizer.py
// (MIT), except: boundaries are "not an ASCII letter or digit" instead of \b
// (so file_<uuid> matches), and the hyphenless 32-hex form is not detected
// (it looks like an MD5 digest).

// genUUIDScore is the fixed score of every UUID finding: 0.30, the server's
// default threshold; a threshold above it yields no UUIDs.
//
// A higher score would replace an overlapping URL, email, SECRET or GLiNER span
// and leave the rest in clear text; at 0.30 every other passing span scores at
// least as much. A higher-scoring pattern sub-span evicts the UUID
// (TestUUIDEngine_NoCoverageLoss).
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
