package recognizers

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityIntlB returns the second set of international recognizers added for
// Presidio parity (KR, NG, PH, ZA).
// anonde.go's patternRecognizers() appends its output, so every engine
// constructor (patterns-only and the -tags ner variants) picks them up
// without another edit to anonde.go.
//
// Enablement follows anonde's default (it deliberately differs from
// Presidio, which ships its ZA set disabled): a recognizer whose finding is
// proven by a published checksum runs on every document; a format-only
// recognizer keeps a match only when one of its context keywords sits nearby
// (RequireContext). In this set only ZA_ID_NUMBER (date, citizenship digit,
// Luhn) and the unambiguous +27 / 0027 forms of ZA phone numbers run
// context-free. KR_BRN, KR_FRN and NG_NIN are gated too: their issuers
// publish no check-digit algorithm (NTS), none was reachable (KR FRN), or
// state the number is random (NIMC). ZA_INCOME_TAX_NUMBER has a SARS-published
// Luhn check but a bare ten-digit surface, so like US_NPI it needs both.
//
// Every recognizer here is registered for language "*": the context gate, not
// the language, is the precision guard, and the server's language detection
// only ever answers "de", "en" or "" (so a "ko"-only recognizer would never run
// on an auto-detected Korean document).
//
// Scores. Every score is a multiple of 0.05, so the bench's NER canary (which
// counts non-round scores as model-attributable) never mistakes these pattern
// findings for NER output. Gated recognizers keep their base score at or
// below 0.6, so the +0.35 context boost lands at or below 0.95 and never ties
// a checksum-proven 1.0 from another recognizer on the same span. The overlap
// choices (who wins a shared surface) are pinned in parity_intl_b_test.go.
//
// Every recognizer is wrapped in intlbGuarded, which drops a finding that is
// only part of a longer number, URL or e-mail address: such a finding would
// relabel part of the wider one, and a bare number inside a URL is not the
// ID the recognizer claims.
func ParityIntlB() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		// South Korea (KR_RRN already ships in kr_rrn.go).
		NewKRBRNRecognizer(),
		NewKRFRNRecognizer(),
		NewKRDriverLicenseRecognizer(),
		NewKRPassportRecognizer(),

		// Nigeria.
		NewNGNINRecognizer(),
		NewNGVehicleRegistrationRecognizer(),

		// Philippines.
		NewPHPassportRecognizer(),
		NewPHTINRecognizer(),
		NewPHUMIDRecognizer(),

		// South Africa.
		NewZAIDNumberRecognizer(),
		NewZAPassportRecognizer(),
		NewZAIncomeTaxNumberRecognizer(),
		NewZAVATNumberRecognizer(),
		NewZADriverLicenseRecognizer(),
		NewZACompanyRegistrationRecognizer(),
		NewZATrafficRegisterNumberRecognizer(),
		NewZALicensePlateRecognizer(),
		NewZAPhoneRecognizer(),
	}
}

// intlbTieredRecognizer is one named recognizer assembled from several
// validatedRecognizer tiers that share an entity type and a context list but
// differ in gating or validation. ZA phone numbers are the main case: the
// unambiguous +27 / 0027 tier runs context-free while the national tier keeps
// a match only next to a phone word. ZA plates use two tiers so that only the
// town-code shapes carry the currency-code validator.
//
// Each tier is a plain validatedRecognizer, so the regex, Validate and
// RequireContext semantics are exactly the shared ones in regional.go. The
// wrapper only merges the tiers' findings: on an identical span it keeps the
// highest score, and it stamps every finding with its own name and entity.
type intlbTieredRecognizer struct {
	name      string
	entity    string
	languages []string
	context   []string
	tiers     []intlbTierSpec
}

// intlbTierSpec is one tier: a plain validatedRecognizer (its own
// RequireContext left off) and whether the tier keeps a match only next to a
// context keyword. The gate is applied by intlbTieredRecognizer with
// intlbContextNear, which counts its window in characters, not bytes.
type intlbTierSpec struct {
	v     *validatedRecognizer
	gated bool
}

// intlbTier builds one tier. The tier inherits the parent's name, entity,
// languages and context keywords, so RequireContext gates on the same words
// the engine's context boost uses.
func intlbTier(parent *intlbTieredRecognizer, patterns [][2]any, normalize func(string) string, validate func(string) (bool, float64), requireContext bool) intlbTierSpec {
	t := NewValidatedRecognizer(parent.name, parent.entity, parent.languages, patterns, parent.context)
	t.Normalize = normalize
	t.Validate = validate
	return intlbTierSpec{v: t, gated: requireContext}
}

// intlbSingle turns a configured validatedRecognizer into a one-tier
// intlbTieredRecognizer, moving its RequireContext onto the tier so that the
// gate uses intlbContextNear's character window.
func intlbSingle(v *validatedRecognizer) *intlbTieredRecognizer {
	gated := v.RequireContext
	v.RequireContext = false
	return &intlbTieredRecognizer{
		name:      v.name,
		entity:    v.entity,
		languages: v.languages,
		context:   v.context,
		tiers:     []intlbTierSpec{{v: v, gated: gated}},
	}
}

// intlbContextRunes is the context gate's reach on each side of a match, in
// characters. regional.go's RequireContext window is 48 bytes, which is 48
// characters of Latin text but only 16 of Hangul (three bytes each): too short
// for "외국인등록번호는 다음과 같습니다: …". Counting characters keeps ASCII text
// exactly as the shared gate treats it.
const intlbContextRunes = 48

// intlbContextNear reports whether one of keywords occurs, as a whole word or
// phrase and case-insensitively (regional.go's containsWordCI), within
// intlbContextRunes characters of text[s:e].
func intlbContextNear(text string, s, e int, keywords []string) bool {
	lo := s
	for n := 0; n < intlbContextRunes && lo > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:lo])
		lo -= size
	}
	hi := e
	for n := 0; n < intlbContextRunes && hi < len(text); n++ {
		_, size := utf8.DecodeRuneInString(text[hi:])
		hi += size
	}
	win := strings.ToLower(text[lo:hi])
	for _, kw := range keywords {
		if kw != "" && containsWordCI(win, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func (r *intlbTieredRecognizer) Name() string                 { return r.name }
func (r *intlbTieredRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *intlbTieredRecognizer) SupportedLanguages() []string { return r.languages }

// ContextKeywords implements analyzer.ContextProvider.
func (r *intlbTieredRecognizer) ContextKeywords() map[string][]string {
	if len(r.context) == 0 {
		return nil
	}
	return map[string][]string{r.entity: r.context}
}

// Analyze runs every tier and merges their findings.
func (r *intlbTieredRecognizer) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	type span struct{ s, e int }
	best := map[span]analyzer.RecognizerResult{}
	for _, t := range r.tiers {
		res, err := t.v.Analyze(ctx, text, entities, language)
		if err != nil {
			return nil, err
		}
		for _, f := range res {
			if t.gated && !intlbContextNear(text, f.Start, f.End, r.context) {
				continue
			}
			k := span{f.Start, f.End}
			if cur, ok := best[k]; !ok || f.Score > cur.Score {
				best[k] = f
			}
		}
	}
	if len(best) == 0 {
		return nil, nil
	}
	out := make([]analyzer.RecognizerResult, 0, len(best))
	for _, f := range best {
		f.RecognizerName = r.name
		f.EntityType = r.entity
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].End < out[j].End
	})
	return out, nil
}

// intlbGuarded wraps every recognizer of this file and drops each of its
// findings that is only part of a longer token. A finding that outscores a
// longer, overlapping finding from another recognizer takes the type of the
// bytes it covers; RemoveConflicts keeps the rest of the longer span covered,
// but the token is then reported as two findings of two types: a nine-digit
// TIN read inside the phone number "+234 803 123 4567", or an ID at the end of
// a URL path. Only the wrapped recognizer's own findings are dropped, so the
// guard can never remove coverage the engine had without these recognizers.
type intlbGuarded struct{ analyzer.EntityRecognizer }

// ContextKeywords forwards the wrapped recognizer's keywords (nil when it
// has none, or hides them on purpose like ZAPhoneRecognizer).
func (g intlbGuarded) ContextKeywords() map[string][]string {
	if cp, ok := g.EntityRecognizer.(analyzer.ContextProvider); ok {
		return cp.ContextKeywords()
	}
	return nil
}

// Analyze runs the wrapped recognizer and filters its findings.
func (g intlbGuarded) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	res, err := g.EntityRecognizer.Analyze(ctx, text, entities, language)
	if err != nil || len(res) == 0 {
		return res, err
	}
	out := make([]analyzer.RecognizerResult, 0, len(res))
	for _, f := range res {
		if !intlbEmbedded(text, f.Start, f.End) {
			out = append(out, f)
		}
	}
	return out, nil
}

// intlbEmbedded reports whether text[start:end] is only part of a longer
// token:
//   - another digit group, a "+" or a closing parenthesis after a digit right
//     before it, directly or across one separator (" ", "-", ".", "/"): the
//     tail of a phone number such as "+27 4123456784", "917 123 456 7890",
//     "(02) 123 456 789" or "+49 (0)3012345678", or "234 803 123" read after
//     the "+" of "+234 803 123 4567";
//   - another digit group right after it, directly or across one separator:
//     the head of a longer number;
//   - a last group of exactly five digits followed by a town name: the
//     German postal code and town ("NE 68501 Lincoln", "123-45-67891 Seoul")
//     that DEPostalCodeRecognizer reports from those five digits onward;
//   - lying inside a URL or e-mail address in the same whitespace-delimited
//     token, as URLRecognizer and EmailRecognizer match them (urlRE,
//     emailRE). A finding that only partly overlaps one is kept: in
//     "030 1234567-anna@praxis.de" the e-mail match starts at "1234567",
//     and dropping the phone number would leave "030 " in clear text. The
//     conflict resolver gives each its own bytes. Other fields of the token,
//     such as the NIN in minified {"nin":"12345678901","email":"jane@example.com"},
//     are kept.
//
// The \b anchors in this set's patterns already reject letters and digits
// that touch the match directly; this catches what \b lets through.
func intlbEmbedded(text string, start, end int) bool {
	i := start
	if i > 0 && intlbIsSep(text[i-1]) {
		i--
	}
	if i > 0 && (intlbIsDigit(text[i-1]) || text[i-1] == '+') {
		return true
	}
	if i > 1 && text[i-1] == ')' && intlbIsDigit(text[i-2]) {
		return true
	}
	j := end
	if j < len(text) && intlbIsSep(text[j]) {
		j++
	}
	if j < len(text) && intlbIsDigit(text[j]) {
		return true
	}
	if intlbPLZTownTail(text, start, end) {
		return true
	}
	ts, te := start, end
	for ts > 0 && !intlbIsSpace(text[ts-1]) {
		ts--
	}
	for te < len(text) && !intlbIsSpace(text[te]) {
		te++
	}
	tok := text[ts:te]
	if !strings.Contains(tok, "://") && !strings.Contains(tok, "@") && !strings.Contains(strings.ToLower(tok), "www.") {
		return false
	}
	s, e := start-ts, end-ts
	for _, re := range []*regexp.Regexp{urlRE, emailRE} {
		for _, m := range re.FindAllStringIndex(tok, -1) {
			if m[0] <= s && e <= m[1] {
				return true
			}
		}
	}
	return false
}

// intlbPLZTownTail mirrors de_postal_code.go's dePLZWithCityRE from the
// right end of text[start:end]: the match ends in exactly five digits, then
// horizontal whitespace, a capital (A-Z, Ä, Ö, Ü) and a lower-case letter.
func intlbPLZTownTail(text string, start, end int) bool {
	n := 0
	for end-n > start && intlbIsDigit(text[end-n-1]) {
		n++
	}
	if n != 5 {
		return false
	}
	j := end
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if j == end || j >= len(text) {
		return false
	}
	r, size := utf8.DecodeRuneInString(text[j:])
	if !(r >= 'A' && r <= 'Z' || r == 'Ä' || r == 'Ö' || r == 'Ü') {
		return false
	}
	r, _ = utf8.DecodeRuneInString(text[j+size:])
	return r >= 'a' && r <= 'z' || r == 'ä' || r == 'ö' || r == 'ü' || r == 'ß' || r == '-'
}

func intlbIsDigit(c byte) bool { return c >= '0' && c <= '9' }
func intlbIsSep(c byte) bool   { return c == ' ' || c == '-' || c == '.' || c == '/' }
func intlbIsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// intlbDigits keeps only the ASCII digits of s. Used as a Normalize hook where
// an identifier may be printed with spaces, hyphens, dots or slashes.
func intlbDigits(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

// intlbValidDate reports whether yy/mm/dd (two-digit year) is a real calendar
// date in either the 1900s or the 2000s. Feb 29 is accepted when the year is a
// leap year in either century; for a two-digit year that is exactly yy%4 == 0
// (1900 is not a leap year but 2000 is, so yy == 0 qualifies through 2000).
// Deliberately time-independent: no "not in the future" check, so a finding
// never flips with the wall clock.
func intlbValidDate(yy, mm, dd int) bool {
	if yy < 0 || yy > 99 || mm < 1 || mm > 12 || dd < 1 {
		return false
	}
	days := [13]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	last := days[mm]
	if mm == 2 && yy%4 == 0 {
		last = 29
	}
	return dd <= last
}

// intlbAtoi2 parses the two ASCII digits at s[i:i+2]. The caller guarantees
// they are digits.
func intlbAtoi2(s string, i int) int {
	return int(s[i]-'0')*10 + int(s[i+1]-'0')
}
