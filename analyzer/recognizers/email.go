package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// emailASCIIPattern is the ASCII e-mail pattern.
const emailASCIIPattern = `\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`

// emailIntlPattern matches an internationalised address (RFC 6531 local part,
// RFC 5890 U-labels in the domain; the TLD stays ASCII).
//
// The local part excludes scripts written without spaces (Han, Kana, Thai,
// Lao, Khmer, Myanmar, plus the kana marks filed under Common), so the
// sentence before "我的邮箱是abc@qq.com" is not swallowed. emailNoSpacePattern
// covers a local part that ends in one of them.
var emailIntlPattern = func() string {
	letter := `[^\P{L}` + emailNoSpaceScripts + `]`
	mark := `[^\P{M}` + emailNoSpaceScripts + `]`
	digit := `[^\P{N}` + emailNoSpaceScripts + `]`
	first := `(?:` + letter + `|` + digit + `|_)`
	atom := `(?:` + letter + `|` + mark + `|` + digit + `|[_%+\-])`
	label := `[\p{L}\p{M}\p{N}\-]+`
	return first + atom + `*(?:\.` + atom + `+)*@` + label + `(?:\.` + label + `)*\.[a-zA-Z]{2,}\b`
}()

// emailNoSpaceScripts are the scripts written without spaces.
const emailNoSpaceScripts = `\p{Han}\p{Hiragana}\p{Katakana}\p{Thai}\p{Lao}\p{Khmer}\p{Myanmar}\x{30FC}\x{FF70}\x{FF9E}\x{FF9F}`

// emailNoSpacePattern matches an address whose local part ends in one of those
// scripts ("王伟@example.com"). It takes the whole run before "@", up to 64
// characters, so words glued in front are redacted with it rather than the
// address left in clear.
const emailNoSpacePattern = `(?:[\p{L}\p{N}][\p{L}\p{M}\p{N}._%+\-]{0,62})?[` + emailNoSpaceScripts + `]@[\p{L}\p{M}\p{N}\-]+(?:\.[\p{L}\p{M}\p{N}\-]+)*\.[a-zA-Z]{2,}\b`

var (
	emailASCIIRE   = regexp.MustCompile(`(?i)` + emailASCIIPattern)
	emailIntlRE    = regexp.MustCompile(`(?i)` + emailIntlPattern)
	emailNoSpaceRE = regexp.MustCompile(`(?i)` + emailNoSpacePattern)
)

// EmailRecognizer detects EMAIL_ADDRESS entities: the union of the ASCII and
// internationalised matches, merged into one span where they overlap.
//
// "\b" knows only ASCII word characters, so the ASCII pattern alone would
// cut "aurélien.rime@…" to "lien.rime@…". The union (not one regex with both
// alternatives, whose matches cannot overlap) keeps every ASCII span.
type EmailRecognizer struct {
	*PatternRecognizer
}

// NewEmailRecognizer detects EMAIL_ADDRESS entities.
func NewEmailRecognizer() *EmailRecognizer {
	return &EmailRecognizer{NewPatternRecognizerWithContext(
		"EmailRecognizer",
		[]string{"EMAIL_ADDRESS"},
		[]string{"*"},
		[]namedPattern{{re: emailASCIIRE, score: 1.0}}, // Analyze below replaces the pattern loop
		[]string{"email", "e-mail", "mail", "address", "sender", "recipient"},
	)}
}

// Analyze implements analyzer.EntityRecognizer.
func (r *EmailRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	spans := emailSpans(text)
	if len(spans) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(spans))
	for _, m := range spans {
		out = append(out, analyzer.RecognizerResult{
			Start:          m[0],
			End:            m[1],
			Score:          1.0,
			EntityType:     "EMAIL_ADDRESS",
			RecognizerName: r.Name(),
		})
	}
	return out, nil
}

// emailSpans returns the spans EmailRecognizer reports, sorted and disjoint.
func emailSpans(text string) [][2]int {
	if strings.IndexByte(text, '@') < 0 {
		return nil
	}
	spans := emailASCIIRE.FindAllStringIndex(text, -1)
	for _, m := range emailIntlRE.FindAllStringIndex(text, -1) {
		if !emailIsASCII(text[m[0]:m[1]]) {
			spans = append(spans, m)
		}
	}
	spans = append(spans, emailNoSpaceRE.FindAllStringIndex(text, -1)...)
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	var out [][2]int
	for _, m := range spans {
		if n := len(out); n > 0 && m[0] < out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], m[1])
			continue
		}
		out = append(out, [2]int{m[0], m[1]})
	}
	return out
}

func emailIsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
