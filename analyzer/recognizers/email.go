package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// emailASCIIPattern is the pattern anonde has always used for e-mail
// addresses.
const emailASCIIPattern = `\b[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}\b`

// emailIntlPattern matches an internationalised address (RFC 6531 local part,
// RFC 5890 U-labels in the domain). The local part is a dot-atom of letters,
// combining marks and digits of any script plus "_ % + -", starting with a
// letter, digit or "_"; a dot-atom has no empty part, so the local part never
// crosses "..". The domain is a dot-atom of labels of letters, marks, digits
// and "-" of any script, and the top-level domain stays ASCII.
//
// The local part takes no letter, mark or digit of a script written without
// spaces between words (Han, Hiragana, Katakana, Thai, Lao, Khmer, Myanmar,
// and the kana length and voicing marks U+30FC, U+FF70, U+FF9E, U+FF9F, which
// Unicode files under the Common script): there a run of letters before an
// address is the sentence in front of it, as in "我的邮箱是abc@qq.com", not
// part of the address.
var emailIntlPattern = func() string {
	const noSpace = `\p{Han}\p{Hiragana}\p{Katakana}\p{Thai}\p{Lao}\p{Khmer}\p{Myanmar}\x{30FC}\x{FF70}\x{FF9E}\x{FF9F}`
	letter := `[^\P{L}` + noSpace + `]`
	mark := `[^\P{M}` + noSpace + `]`
	digit := `[^\P{N}` + noSpace + `]`
	first := `(?:` + letter + `|` + digit + `|_)`
	atom := `(?:` + letter + `|` + mark + `|` + digit + `|[_%+\-])`
	label := `[\p{L}\p{M}\p{N}\-]+`
	return first + atom + `*(?:\.` + atom + `+)*@` + label + `(?:\.` + label + `)*\.[a-zA-Z]{2,}\b`
}()

var (
	emailASCIIRE = regexp.MustCompile(`(?i)` + emailASCIIPattern)
	emailIntlRE  = regexp.MustCompile(`(?i)` + emailIntlPattern)

	// emailRE is the ASCII pattern alone, for parity_intl_b.go: it drops a
	// finding of its own that overlaps an address in the same token, before
	// the conflict resolver runs. A wider regex there would only drop more:
	// "Tel. 030 1234567-anna.müller@praxis.de" would lose the phone number,
	// and the e-mail span does not cover "030 ".
	emailRE = emailASCIIRE
)

// EmailRecognizer detects EMAIL_ADDRESS entities. It reports the matches of
// the ASCII pattern and those of the internationalised pattern that hold a
// non-ASCII character, and merges overlapping ones into one span.
//
// Go's "\b" knows only ASCII word characters, so the ASCII pattern alone
// starts a match after the last non-ASCII letter: "aurélien.rime@…" was found
// as "lien.rime@…" and "auré" stayed in clear text, and a domain with a
// non-ASCII label ("jan@müller.de") was not found at all.
//
// Taking the union keeps every span the ASCII pattern finds, whatever the
// internationalised pattern does with the same text (one regex with both
// alternatives cannot: its matches do not overlap, so on "é@x.com@y.com" the
// first address takes "x.com", which the ASCII pattern reads as the local
// part of the second). ASCII text gives exactly the spans it always gave.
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
	if strings.IndexByte(text, '@') < 0 {
		return nil, nil
	}
	spans := emailASCIIRE.FindAllStringIndex(text, -1)
	for _, m := range emailIntlRE.FindAllStringIndex(text, -1) {
		if !emailIsASCII(text[m[0]:m[1]]) {
			spans = append(spans, m)
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	var out []analyzer.RecognizerResult
	for _, m := range spans {
		if n := len(out); n > 0 && m[0] < out[n-1].End {
			out[n-1].End = max(out[n-1].End, m[1])
			continue
		}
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

func emailIsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
