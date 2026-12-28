package recognizers

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anonde-io/anonde/analyzer"
)

// ParityIntlB returns the Korean, Nigerian, Philippine and South African
// recognizers. Checksum-proven ones run everywhere; format-only ones need a
// context keyword (RequireContext). All use language "*" and intlbGuarded.
//
// Scores are multiples of 0.05 so the NER canary does not mistake them for
// model output. Gated base scores stay at or below 0.6 so the +0.35 context
// boost never ties a checksum-proven 1.0.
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

// intlbTieredRecognizer merges several validatedRecognizer tiers that share an
// entity type and context list but differ in gating or validation (for example
// the context-free +27 phone tier and the gated national tier). On an
// identical span it keeps the highest score.
type intlbTieredRecognizer struct {
	name      string
	entity    string
	languages []string
	context   []string
	tiers     []intlbTierSpec
	// boostless hides the context words from the engine's boost; the gate still uses them.
	boostless bool
}

// intlbTierSpec is one tier and whether it needs a context keyword nearby.
type intlbTierSpec struct {
	v     *validatedRecognizer
	gated bool
}

// intlbTier builds a tier that inherits the parent's name, entity, languages and context words.
func intlbTier(parent *intlbTieredRecognizer, patterns [][2]any, normalize func(string) string, validate func(string) (bool, float64), requireContext bool) intlbTierSpec {
	t := NewValidatedRecognizer(parent.name, parent.entity, parent.languages, patterns, parent.context)
	t.Normalize = normalize
	t.Validate = validate
	return intlbTierSpec{v: t, gated: requireContext}
}

// intlbSingle wraps a validatedRecognizer as one tier, moving RequireContext onto the
// tier so the gate uses the character window.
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

// intlbContextRunes is the context gate's reach in characters. regional.go counts
// 48 bytes, only 16 Hangul characters.
const intlbContextRunes = 48

// intlbContextNear reports whether a keyword occurs as a whole word within intlbContextRunes of text[s:e].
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

// intlbEngineBoosts reports whether the engine's context boost reaches f. Only
// the window around f is passed, so a long text is not lowercased per finding.
func intlbEngineBoosts(text string, f analyzer.RecognizerResult, keywords []string) bool {
	cfg := analyzer.DefaultContextEnhancement()
	lo, hi := max(0, f.Start-cfg.WindowChars), min(len(text), f.End+cfg.WindowChars)
	g := f
	g.Start, g.End = f.Start-lo, f.End-lo
	out := analyzer.EnhanceWithContext(text[lo:hi], []analyzer.RecognizerResult{g}, map[string][]string{f.EntityType: keywords}, cfg)
	return out[0].Score > f.Score
}

func (r *intlbTieredRecognizer) Name() string                 { return r.name }
func (r *intlbTieredRecognizer) SupportedEntities() []string  { return []string{r.entity} }
func (r *intlbTieredRecognizer) SupportedLanguages() []string { return r.languages }

func (r *intlbTieredRecognizer) ContextKeywords() map[string][]string {
	if len(r.context) == 0 || r.boostless {
		return nil
	}
	return map[string][]string{r.entity: r.context}
}

func (r *intlbTieredRecognizer) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	type span struct{ s, e int }
	best := map[span]analyzer.RecognizerResult{}
	for _, t := range r.tiers {
		res, err := t.v.Analyze(ctx, text, entities, language)
		if err != nil {
			return nil, err
		}
		for _, f := range res {
			if t.gated {
				if !intlbContextNear(text, f.Start, f.End, r.context) {
					continue
				}
				// The gate reaches 48 characters, the engine's boost 80 bytes:
				// a Hangul keyword can pass one and miss the other.
				if !r.boostless && !intlbEngineBoosts(text, f, r.context) {
					f.Score = math.Min(f.Score+analyzer.DefaultContextEnhancement().Boost, 1.0)
				}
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

// intlbGuarded drops findings that are only part of a longer token (a TIN inside a phone
// number, an ID at the end of a URL path), which would otherwise split the wider finding in
// two types. Only its own findings are dropped.
type intlbGuarded struct{ analyzer.EntityRecognizer }

// ContextKeywords forwards the wrapped keywords (ZAPhoneRecognizer hides them on purpose).
func (g intlbGuarded) ContextKeywords() map[string][]string {
	if cp, ok := g.EntityRecognizer.(analyzer.ContextProvider); ok {
		return cp.ContextKeywords()
	}
	return nil
}

func (g intlbGuarded) Analyze(ctx context.Context, text string, entities []string, language string) ([]analyzer.RecognizerResult, error) {
	res, err := g.EntityRecognizer.Analyze(ctx, text, entities, language)
	if err != nil || len(res) == 0 {
		return res, err
	}
	links := &intlbLinks{text: text}
	out := make([]analyzer.RecognizerResult, 0, len(res))
	for _, f := range res {
		if !intlbEmbedded(text, f.Start, f.End, language, links) {
			out = append(out, f)
		}
	}
	return out, nil
}

// intlbEmbedded reports whether text[start:end] is only part of a longer token:
// the tail of a phone number or the head of a longer number (directly or
// across one separator; across a space only inside a phone number), five
// digits followed by a town name ("NE 68501 Lincoln") in a German request,
// or a span inside a URL or e-mail. A partial overlap is kept so the phone in
// "030 1234567-anna@praxis.de" is not left in clear text.
//
// \b already rejects adjacent letters and digits; this catches what it lets through.
func intlbEmbedded(text string, start, end int, language string, links *intlbLinks) bool {
	if intlbIsDigit(text[start]) || text[start] == '+' {
		i, spaced := start, false
		if i > 0 && intlbIsSep(text[i-1]) {
			i, spaced = i-1, text[i-1] == ' '
		}
		if i > 0 && (intlbIsDigit(text[i-1]) || text[i-1] == '+') && (!spaced || intlbPhoneJoined(text, start, end)) {
			return true
		}
		if i > 1 && text[i-1] == ')' && intlbIsDigit(text[i-2]) {
			return true
		}
	}
	if intlbIsDigit(text[end-1]) {
		j, spaced := end, false
		if j < len(text) && intlbIsSep(text[j]) {
			j, spaced = j+1, text[j] == ' '
		}
		if j < len(text) && intlbIsDigit(text[j]) && (!spaced || intlbPhoneJoined(text, start, end)) {
			return true
		}
	}
	// DEPostalCodeRecognizer, which covers the PLZ and town, runs only for "de".
	if language == "de" && intlbPLZTownTail(text, start, end) {
		return true
	}
	if !links.found && !intlbNearLinkMarker(text, start, end) {
		return false
	}
	return links.contain(start, end)
}

// intlbPhoneReach bounds the walk around a span for a phone number; phoneRE
// matches are shorter.
const intlbPhoneReach = 32

// intlbPhoneJoined reports whether a phoneRE match overlaps text[start:end] and
// reaches past it, so the neighbouring digits are the rest of a phone number.
func intlbPhoneJoined(text string, start, end int) bool {
	lo, hi := start, end
	for lo > 0 && start-lo < intlbPhoneReach && intlbPhoneByte(text[lo-1]) {
		lo--
	}
	for hi < len(text) && hi-end < intlbPhoneReach && intlbPhoneByte(text[hi]) {
		hi++
	}
	// One more byte each side keeps \b as it is in the whole text.
	lo, hi = max(0, lo-1), min(len(text), hi+1)
	for _, m := range phoneRE.FindAllStringIndex(text[lo:hi], -1) {
		ms, me := lo+m[0], lo+m[1]
		if ms < end && start < me && (ms < start || me > end) {
			return true
		}
	}
	return false
}

func intlbPhoneByte(c byte) bool {
	return intlbIsDigit(c) || intlbIsSpace(c) || c == '+' || c == '(' || c == ')' || c == '-' || c == '.'
}

// intlbLinkReach bounds the walk for "://", "@" or "www." around a span
// before the whole text is scanned for URLs and e-mails.
const intlbLinkReach = 256

// intlbNearLinkMarker reports whether the span's whitespace-delimited token,
// within intlbLinkReach bytes, contains "://", "@" or "www.".
func intlbNearLinkMarker(text string, start, end int) bool {
	ts, te := start, end
	for ts > 0 && start-ts < intlbLinkReach && !intlbIsSpace(text[ts-1]) {
		ts--
	}
	for te < len(text) && te-end < intlbLinkReach && !intlbIsSpace(text[te]) {
		te++
	}
	tok := text[ts:te]
	return strings.Contains(tok, "://") || strings.Contains(tok, "@") || strings.Contains(strings.ToLower(tok), "www.")
}

// intlbLinks holds the URL and e-mail spans of one text, found on first use, so
// a document is scanned once per Analyze call and not once per finding.
type intlbLinks struct {
	text  string
	found bool
	spans [2][][]int // urlRE and emailRE matches, each in text order
}

// contain reports whether a URL or e-mail contains text[s:e].
func (l *intlbLinks) contain(s, e int) bool {
	if !l.found {
		l.found = true
		l.spans[0] = urlRE.FindAllStringIndex(l.text, -1)
		l.spans[1] = emailRE.FindAllStringIndex(l.text, -1)
	}
	for _, sp := range l.spans {
		i := sort.Search(len(sp), func(i int) bool { return sp[i][1] > s })
		if i < len(sp) && sp[i][0] <= s && e <= sp[i][1] {
			return true
		}
	}
	return false
}

// intlbPLZTownTail reports whether the match ends in five digits, then a capitalised town
// name, as de_postal_code.go's dePLZWithCityRE reads them.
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

// intlbDigits keeps only the ASCII digits of s.
func intlbDigits(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

// intlbValidDate reports whether yy/mm/dd is a real date in the 1900s or 2000s.
// Time-independent on purpose, so a finding never flips with the wall clock.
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

// intlbAtoi2 parses two ASCII digits at s[i:i+2].
func intlbAtoi2(s string, i int) int {
	return int(s[i]-'0')*10 + int(s[i+1]-'0')
}
