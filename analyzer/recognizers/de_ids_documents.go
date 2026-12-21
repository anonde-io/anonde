package recognizers

import (
	"regexp"
	"strings"
)

// German identity documents and health-system numbers that share one surface
// (eight to ten upper-case letters and digits): Personalausweis, Reisepass,
// Krankenversichertennummer (KVNR), lebenslange Arztnummer (LANR) and
// Betriebsstättennummer (BSNR).
//
// One token can satisfy several of these formats: "M700048120" (synthetic)
// is a valid KVNR and a valid ICAO document number, and a nine-digit number
// can be a LANR, a BSNR or a passport number. deIDsScanDocuments therefore
// classifies every token once, giving it to exactly one kind: the kind whose
// context word is nearest, else the only kind valid without context, else a
// fixed priority. The five recognizers below each keep their own kind, so no
// two of them ever report the same span (an exact tie the engine would
// settle at random).
//
// Sources:
//
//   - Personalausweis: PAuswV Anlage 3 (serial number of nine characters from
//     C F G H J K L M N P R T V W X Y Z and digits; provisional and
//     replacement ID cards: one letter plus seven digits).
//     https://www.gesetze-im-internet.de/pauswv/anlage_3.html
//     The PAuswV lists digits 1-9 only; cards issued earlier carry 0, so 0 is
//     accepted.
//   - Reisepass: PassV Anlage 11 note 9 (same alphabet, nine characters;
//     provisional passports: one letter plus seven digits).
//     https://www.gesetze-im-internet.de/passv_2007/anlage_11.html
//   - Check digit of both: ICAO Doc 9303 Part 3, check digits in the MRZ
//     (weights 7, 3, 1; A-Z = 10-35; filler "<" = 0; modulo 10). The check
//     digit is NOT one of the nine serial characters: it follows them in the
//     machine-readable zone (TD1 line 1 for the ID card, TD3 line 2 for the
//     passport) and on forms that ask for the ten-character number. Presidio's
//     DeIdCardRecognizer and DePassportRecognizer validate the ninth serial
//     character as a check digit over the first eight, which rejects about
//     nine in ten real serial numbers; this file does not copy that.
//   - KVNR: § 290 SGB V; format and check digit from KBV Datensatzbeschreibung
//     KVDT v6.10 (27.11.2026), field 3119 "Versicherten_ID" and rule 054
//     (format "annnnnnnnP"): the letter becomes two digits (A=01 ... Z=26),
//     the ten digits are weighted 1, 2, 1, 2, ..., the digit sums of the
//     products are added, and the check digit is that sum modulo 10.
//     https://update.kbv.de/ita-update/Abrechnung/KBV_ITA_VGEX_Datensatzbeschreibung_KVDT.pdf
//   - LANR: KBV Richtlinie nach § 75 Abs. 7 SGB V (Arztnummern-Richtlinie,
//     1.1.2024) § 2: six-digit number, check digit, two-digit Fachgruppe.
//     Check digit from KVDT v6.10 rules 050 / 056 and their footnote 5: digits
//     1-6 weighted 4, 9, 4, 9, 4, 9; the check digit is the difference of the
//     sum modulo 10 to 10 (a difference of 10 gives 0).
//     https://www.kbv.de/documents/infothek/rechtsquellen/weitere-vertraege/praxen/arzt-und-betriebsstaettennummer/Arztnummern_Richtlinie.pdf
//   - BSNR: Arztnummern-Richtlinie § 6 and Anlage 1 (nine digits, the first
//     two a KV Landes- or Bezirksstelle code), KVDT v6.10 rules 049, 061, 062
//     and 162 (allowed region codes; "35kk..." hospital and "74kk..." SAPV
//     numbers carry the region in digits 3-4). No check digit exists, so a
//     BSNR is context-gated.
//
// Gating:
//
//   - KVNR: checksum, no context needed.
//   - ID card / passport: ten characters whose last is the ICAO check digit
//     of the nine before it, with at least one letter: no context needed. All
//     other forms (nine-character serial, failed check digit, provisional
//     eight-character numbers) need a German document word nearby
//     (deIDsDocGated). In a German-language request ("de", "de-DE", ...) an
//     English document word ("passport", "id card") counts too. All-digit
//     tokens are never documents here (except in an ID card MRZ line), see
//     deIDsClassifyDocument.
//   - LANR: checksum and a context word (bare nine digits; a tenth of all
//     nine-digit numbers pass the checksum).
//   - BSNR: region code and a context word.

var (
	// deIDsIDCardContext and deIDsPassportContext decide between the two
	// documents and feed the engine's context boost. They hold English words
	// too ("passport"), so they gate only in German-language requests: in
	// English text a "passport number" is more often American or Indian,
	// and the 8- and 9-character German shapes overlap those (US_PASSPORT
	// "[A-Z]\d{8}", IN_PASSPORT "[A-Z]\d{7}", both English-only).
	// deIDsDocGateContext gates in every language.
	deIDsIDCardContext = deIDsContext{
		words: []string{"perso", "id card", "identity card", "national id", "id-karte", "personalausweis", "personalausweisnummer", "ausweis", "ausweisnummer"},
		stems: []string{"ausweis", "identitätskarte"},
	}
	deIDsPassportContext = deIDsContext{
		words: []string{"pass", "pass-nr", "passnr", "passport", "passport no", "passport number", "travel document", "mrz", "reisepassnummer"},
		stems: []string{"reisepass", "passnummer", "passport"},
	}
	// deIDsDocGateContext is what a document number without a passing check
	// digit needs nearby: German document words, or an English phrase that
	// names the German document.
	deIDsDocGateContext = deIDsContext{
		// The lower-case word "pass" does not gate: it is also English
		// ("boarding pass"). The capitalised German noun "Pass" does (see
		// deIDsDocGated), and so do "pass:" and "Pass-Nr." in any case.
		words: []string{"pass-nr", "passnr", "pass nr", "perso"},
		stems: []string{
			"pass:", "ausweis", "reisepass", "passnummer", "identitätskarte",
			"dokumentennummer", "german passport", "german id",
			"german identity", "german national id",
		},
	}
	deIDsKVNRContext = deIDsContext{
		words: []string{"kvnr", "egk", "health insurance number", "insurance number"},
		stems: []string{
			"krankenversichertennummer", "krankenversicherungsnummer",
			"versichertennummer", "versicherten-nr", "versichertennr",
			"versicherten-id", "gesundheitskarte", "versichertenkarte",
			"krankenkasse",
		},
	}
	deIDsLANRContext = deIDsContext{
		words: []string{"lanr", "physician number", "doctor number"},
		stems: []string{"arztnummer", "arzt-nr", "arztnr", "arzt-nummer"},
	}
	deIDsBSNRContext = deIDsContext{
		words: []string{"bsnr", "nbsnr", "bs-nr", "practice number", "betriebsstättennummer"},
		stems: []string{"betriebsstätte", "betriebsstaette", "praxisnummer"},
	}
)

// deIDsICAOAlphabet reports whether c may appear in a German ID card or
// passport serial number (PAuswV Anlage 3, PassV Anlage 11; 0 accepted for
// older documents).
func deIDsICAOAlphabet(c byte) bool {
	if c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte("CFGHJKLMNPRTVWXYZ", c) >= 0
}

func deIDsAllICAOAlphabet(s string) bool {
	for i := 0; i < len(s); i++ {
		if !deIDsICAOAlphabet(s[i]) {
			return false
		}
	}
	return s != ""
}

// deIDsICAOCheck returns the ICAO Doc 9303 check digit of s (weights 7, 3,
// 1; digits at face value; A-Z = 10-35; "<" = 0), or -1 if s holds another
// character.
func deIDsICAOCheck(s string) int {
	weights := [3]int{7, 3, 1}
	sum := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v int
		switch {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'A' && c <= 'Z':
			v = int(c-'A') + 10
		case c == '<':
			v = 0
		default:
			return -1
		}
		sum += v * weights[i%3]
	}
	return sum % 10
}

// deIDsKVNRValid checks a KVNR: one letter, eight digits, check digit (KVDT
// field 3119).
func deIDsKVNRValid(s string) bool {
	if len(s) != 10 || s[0] < 'A' || s[0] > 'Z' || !digitsOnly(s[1:]) {
		return false
	}
	letter := int(s[0]-'A') + 1
	digits := [10]int{letter / 10, letter % 10}
	for i := 1; i <= 8; i++ {
		digits[i+1] = int(s[i] - '0')
	}
	sum := 0
	for i, d := range digits {
		p := d * (1 + i%2)
		sum += p/10 + p%10
	}
	return sum%10 == int(s[9]-'0')
}

// deIDsLANRValid checks the LANR check digit at position 7 (KVDT rules 050 / 056).
func deIDsLANRValid(s string) bool {
	if len(s) != 9 || !digitsOnly(s) {
		return false
	}
	weights := [6]int{4, 9, 4, 9, 4, 9}
	sum := 0
	for i, w := range weights {
		sum += int(s[i]-'0') * w
	}
	return (10-sum%10)%10 == int(s[6]-'0')
}

// deIDsBSNRRegion reports whether kk is a KV Landes- or Bezirksstelle code:
// KVDT rule 162 plus the Bezirksstellen 89-91 that Anlage 1 of the
// Arztnummern-Richtlinie still lists.
func deIDsBSNRRegion(kk int) bool {
	switch {
	case kk >= 1 && kk <= 3, kk >= 6 && kk <= 21, kk == 24, kk == 25, kk == 27,
		kk == 28, kk == 31, kk >= 37 && kk <= 73, kk >= 78 && kk <= 81, kk == 83,
		kk >= 85 && kk <= 91, kk >= 93 && kk <= 96, kk == 98, kk == 99:
		return true
	}
	return false
}

// deIDsBSNRValid checks the structure of a BSNR: nine digits led by a region
// code, or by 35 (hospitals) or 74 (SAPV) followed by a region code.
func deIDsBSNRValid(s string) bool {
	if len(s) != 9 || !digitsOnly(s) {
		return false
	}
	kk := int(s[0]-'0')*10 + int(s[1]-'0')
	if deIDsBSNRRegion(kk) {
		return true
	}
	if kk == 35 || kk == 74 {
		return deIDsBSNRRegion(int(s[2]-'0')*10 + int(s[3]-'0'))
	}
	return false
}

// deIDsDocKind is the kind deIDsScanDocuments gives a token.
type deIDsDocKind uint8

const (
	deIDsKindNone deIDsDocKind = iota
	deIDsKindIDCard
	deIDsKindPassport
	deIDsKindKVNR
	deIDsKindLANR
	deIDsKindBSNR
	// deIDsKindDocument is an ID card or a passport, before
	// deIDsScanDocuments decides which.
	deIDsKindDocument
)

// deIDsDocHit is a classified token.
type deIDsDocHit struct {
	deIDsSpan
	kind deIDsDocKind
}

// deIDsDocCandidate is one reading of a token.
type deIDsDocCandidate struct {
	kind  deIDsDocKind
	score float64
	gated bool // needs a context word of its kind
}

// deIDsDocPriority breaks a tie when no context word decides: the shape
// that defines the kind beats one that merely allows it ("M700048120" is a
// KVNR by definition; an ID card serial only sometimes looks like that).
var deIDsDocPriority = map[deIDsDocKind]int{
	deIDsKindKVNR:     0,
	deIDsKindLANR:     1,
	deIDsKindBSNR:     2,
	deIDsKindDocument: 3,
}

// deIDsMRZPassportRE finds the document number of a passport's MRZ line 2
// (TD3): nine characters, the check digit, then the nationality "D<<". The
// nationality is glued to the check digit, so deIDsTokens alone would see
// an eleven-character token.
var deIDsMRZPassportRE = regexp.MustCompile(`([0-9A-Z]{9}[0-9])D<<`)

// deIDsScanDocuments classifies every identity-document and health-system
// token in text.
func deIDsScanDocuments(text, language string) []deIDsDocHit {
	var lower string // lower-cased on the first candidate token
	var hits []deIDsDocHit
	urls := deIDsURLs(text)

	// MRZ passport line: the "D<<" after the check digit marks a passport.
	for _, m := range deIDsMRZPassportRE.FindAllStringSubmatchIndex(text, -1) {
		s, e := m[2], m[3]
		if urls.contains(s) {
			continue
		}
		if s > 0 {
			c := text[s-1]
			if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || c == '<' {
				continue
			}
		}
		tok := text[s:e]
		if !deIDsAllICAOAlphabet(tok[:9]) || deIDsICAOCheck(tok[:9]) != int(tok[9]-'0') {
			continue
		}
		hits = append(hits, deIDsDocHit{deIDsSpan{s, e, deIDsScoreValidated}, deIDsKindPassport})
	}

	for _, m := range deIDsTokens(text, 8, 10) {
		s, e := m[0], m[1]
		if !deIDsIsolated(text, urls, s, e) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if h, ok := deIDsClassifyDocument(text, lower, language, s, e); ok {
			hits = append(hits, h)
		}
	}
	return hits
}

// deIDsClassifyDocument gives the token text[s:e] one kind, or none.
func deIDsClassifyDocument(text, lower, language string, s, e int) (deIDsDocHit, bool) {
	tok := text[s:e]
	allDigits := digitsOnly(tok)
	if allDigits && deIDsAfterPhonePrefix(text, s) {
		return deIDsDocHit{}, false
	}
	// TD1 line 1 of an ID card: "IDD<<" + serial + check digit.
	idMRZ := s >= 5 && text[s-5:s] == "IDD<<"

	var cands []deIDsDocCandidate
	switch len(tok) {
	case 10:
		if deIDsKVNRValid(tok) {
			cands = append(cands, deIDsDocCandidate{deIDsKindKVNR, deIDsScoreValidated, false})
		}
		if deIDsAllICAOAlphabet(tok[:9]) && isASCIIDigit(tok[9]) && (deIDsHasLetter(tok[:9]) || idMRZ) {
			if deIDsICAOCheck(tok[:9]) == int(tok[9]-'0') {
				cands = append(cands, deIDsDocCandidate{deIDsKindDocument, deIDsScoreValidated, false})
			} else {
				cands = append(cands, deIDsDocCandidate{deIDsKindDocument, deIDsScoreSoft, true})
			}
		}
	case 9:
		// At least one letter is required. The alphabet allows an all-digit
		// serial, but drawn uniformly from its 26 characters that happens
		// for fewer than one in 10,000 serials, while all-digit
		// nine-character numbers are often LANRs, BSNRs or other
		// countries' passport numbers.
		if deIDsAllICAOAlphabet(tok) && deIDsHasDigit(tok) && deIDsHasLetter(tok) {
			cands = append(cands, deIDsDocCandidate{deIDsKindDocument, deIDsScoreContext, true})
		}
		if allDigits {
			if deIDsLANRValid(tok) {
				cands = append(cands, deIDsDocCandidate{deIDsKindLANR, deIDsScoreValidated, true})
			}
			if deIDsBSNRValid(tok) {
				cands = append(cands, deIDsDocCandidate{deIDsKindBSNR, deIDsScoreContext, true})
			}
		}
	case 8:
		// Provisional or replacement ID card / passport: letter + 7 digits.
		if tok[0] >= 'A' && tok[0] <= 'Z' && digitsOnly(tok[1:]) {
			cands = append(cands, deIDsDocCandidate{deIDsKindDocument, deIDsScoreContext, true})
		}
	}
	if len(cands) == 0 {
		return deIDsDocHit{}, false
	}

	rankID := deIDsKeywordRank(lower, s, e, deIDsIDCardContext)
	rankPass := deIDsKeywordRank(lower, s, e, deIDsPassportContext)
	rankOf := func(k deIDsDocKind) int {
		switch k {
		case deIDsKindKVNR:
			return deIDsKeywordRank(lower, s, e, deIDsKVNRContext)
		case deIDsKindLANR:
			return deIDsKeywordRank(lower, s, e, deIDsLANRContext)
		case deIDsKindBSNR:
			return deIDsKeywordRank(lower, s, e, deIDsBSNRContext)
		case deIDsKindDocument:
			if idMRZ {
				return 0
			}
			r := deIDsMinRank(rankID, rankPass)
			if r == deIDsNoRank && deIDsDocGated(text, lower, s, e) {
				// Only a gate word is near ("dokumentennummer"): eligible,
				// ranked behind any kind with a word of its own.
				r = 2*deIDsContextWindow + 2
			}
			return r
		}
		return deIDsNoRank
	}

	// In a German-language request any document word opens the gate,
	// English labels included ("Passport: …" in a German form): no English
	// recognizer runs there to claim the number. Elsewhere only German
	// gate words do, so US_PASSPORT and IN_PASSPORT keep "passport number
	// X12345678".
	docGate := deIDsDocGated(text, lower, s, e) ||
		(deIDsGermanLanguage(language) && deIDsMinRank(rankID, rankPass) != deIDsNoRank)

	best := -1
	bestRank := deIDsNoRank
	for i, c := range cands {
		r := rankOf(c.kind)
		if c.gated && (r == deIDsNoRank ||
			(c.kind == deIDsKindDocument && !idMRZ && !docGate)) {
			continue
		}
		if best < 0 || deIDsRankLess(r, bestRank) ||
			(r == bestRank && deIDsDocPriority[c.kind] < deIDsDocPriority[cands[best].kind]) {
			best, bestRank = i, r
		}
	}
	if best < 0 {
		return deIDsDocHit{}, false
	}
	c := cands[best]
	kind := c.kind
	if kind == deIDsKindDocument {
		kind = deIDsKindIDCard
		if !idMRZ && rankPass != deIDsNoRank && deIDsRankLess(rankPass, rankID) {
			kind = deIDsKindPassport
		}
	}
	return deIDsDocHit{deIDsSpan{s, e, c.score}, kind}, true
}

// deIDsGermanLanguage reports whether language is German ("de", "de-DE",
// "de_AT", ...).
func deIDsGermanLanguage(language string) bool {
	return language == "de" || strings.HasPrefix(language, "de-") || strings.HasPrefix(language, "de_")
}

// deIDsDocGated reports whether a document number without a passing check
// digit at text[s:e] has a gate word near: one of deIDsDocGateContext, or
// the German noun "Pass" written with its capital ("Pass-ID", "mit dem Pass").
func deIDsDocGated(text, lower string, s, e int) bool {
	return deIDsHasContext(lower, s, e, deIDsDocGateContext) || deIDsCasedWordNear(text, s, e, "Pass")
}

// deIDsCasedWordNear reports whether w, matched case-sensitively as a whole
// word (no ASCII letter or digit on either side), occurs within
// deIDsContextWindow bytes of text[s:e].
func deIDsCasedWordNear(text string, s, e int, w string) bool {
	lo, hi := s-deIDsContextWindow, e+deIDsContextWindow
	if lo < 0 {
		lo = 0
	}
	if hi > len(text) {
		hi = len(text)
	}
	edge := func(i int) bool {
		if i < 0 || i >= len(text) {
			return true
		}
		c := text[i]
		return !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'))
	}
	for from := lo; from < hi; {
		i := strings.Index(text[from:hi], w)
		if i < 0 {
			return false
		}
		a := from + i
		b := a + len(w)
		if (b <= s || a >= e) && edge(a-1) && edge(b) {
			return true
		}
		from = a + 1
	}
	return false
}

// deIDsRankLess reports whether rank a is closer than rank b; deIDsNoRank is
// farthest.
func deIDsRankLess(a, b int) bool {
	if a == deIDsNoRank {
		return false
	}
	return b == deIDsNoRank || a < b
}

// deIDsMinRank returns the closer of two ranks.
func deIDsMinRank(a, b int) int {
	if deIDsRankLess(b, a) {
		return b
	}
	return a
}

// deIDsNewDocRecognizer builds one recognizer over deIDsScanDocuments that
// keeps the tokens of kind.
func deIDsNewDocRecognizer(name, entity string, kind deIDsDocKind, ctx deIDsContext) *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   name,
		entity: entity,
		ctx:    ctx,
		findQ: func(text string, q deIDsQuery) []deIDsSpan {
			var out []deIDsSpan
			for _, h := range deIDsScanDocuments(text, q.language) {
				if h.kind == kind {
					out = append(out, h.deIDsSpan)
				}
			}
			return out
		},
	}
}

// NewDEIDCardRecognizer detects German Personalausweis numbers (DE_ID_CARD).
// See the file comment for format, check digit and gating.
func NewDEIDCardRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEIDCardRecognizer", "DE_ID_CARD", deIDsKindIDCard, deIDsIDCardContext)
}

// NewDEPassportRecognizer detects German Reisepass numbers (DE_PASSPORT). A
// token goes to the passport rather than the ID card when a passport context
// word is closer than an ID-card one, or when it sits in a passport MRZ line.
func NewDEPassportRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEPassportRecognizer", "DE_PASSPORT", deIDsKindPassport, deIDsPassportContext)
}

// NewDEHealthInsuranceRecognizer detects the Krankenversichertennummer
// (KVNR, DE_HEALTH_INSURANCE): the ten-character unchangeable part printed on
// the eGK. Checksum-validated, so it runs without context.
func NewDEHealthInsuranceRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEHealthInsuranceRecognizer", "DE_HEALTH_INSURANCE", deIDsKindKVNR, deIDsKVNRContext)
}

// NewDELANRRecognizer detects the lebenslange Arztnummer (DE_LANR). It needs
// both a valid check digit and a context word.
func NewDELANRRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DELANRRecognizer", "DE_LANR", deIDsKindLANR, deIDsLANRContext)
}

// NewDEBSNRRecognizer detects the Betriebsstättennummer (DE_BSNR). It has no
// check digit, so it needs a valid region code and a context word.
func NewDEBSNRRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEBSNRRecognizer", "DE_BSNR", deIDsKindBSNR, deIDsBSNRContext)
}
