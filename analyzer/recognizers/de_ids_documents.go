package recognizers

import (
	"regexp"
	"strings"
)

// German identity documents and health-system numbers that share one surface
// (8 to 10 upper-case letters and digits): Personalausweis, Reisepass, KVNR,
// LANR and BSNR. One token can fit several formats, so deIDsScanDocuments gives
// each token to exactly one kind: nearest context word, else the only kind
// valid without context, else a fixed priority.
//
// Sources:
//
//   - Personalausweis: PAuswV Anlage 3 (nine characters from CFGHJKLMNPRTVWXYZ
//     and digits; provisional cards: one letter plus seven digits). The
//     PAuswV lists digits 1-9; 0 is accepted because older cards carry it.
//   - Reisepass: PassV Anlage 11 note 9 (same alphabet and shapes).
//   - Check digit of both: ICAO Doc 9303 Part 3 (weights 7, 3, 1; A-Z = 10-35;
//     "<" = 0). It is a tenth character after the nine-character serial.
//     Presidio validates the ninth serial character as a check digit over
//     the first eight, which rejects most real serials; this file does not.
//   - KVNR: § 290 SGB V; KBV KVDT v6.10 field 3119 and rule 054.
//   - LANR: Arztnummern-Richtlinie (§ 75 Abs. 7 SGB V) § 2; check digit from
//     KVDT v6.10 rules 050 / 056.
//   - BSNR: Arztnummern-Richtlinie § 6 and Anlage 1; KVDT v6.10 rules 049, 061,
//     062, 162. No check digit exists, so a BSNR is context-gated.
//
// Gating:
//
//   - KVNR: checksum, no context needed.
//   - ID card / passport: ten characters with a valid ICAO check digit and at
//     least one letter need no context. Other forms need a German document
//     word nearby (deIDsDocGated), or any document word in a German-language
//     request. All-digit tokens are never documents, except in an ID card MRZ.
//   - LANR: checksum and a context word (a tenth of nine-digit numbers pass).
//   - BSNR: region code and a context word.

var (
	// deIDsIDCardContext and deIDsPassportContext decide between the two
	// documents. They hold English words, so they gate only in German-language
	// requests: elsewhere a "passport number" is more often US_PASSPORT or
	// IN_PASSPORT, whose shapes overlap these. deIDsDocGateContext gates always.
	deIDsIDCardContext = deIDsContext{
		words: []string{"perso", "id card", "identity card", "national id", "id-karte", "personalausweis", "personalausweisnummer", "ausweis", "ausweisnummer"},
		stems: []string{"ausweis", "identitätskarte"},
	}
	deIDsPassportContext = deIDsContext{
		words: []string{"pass", "pass-nr", "passnr", "passport", "passport no", "passport number", "travel document", "mrz", "reisepassnummer"},
		stems: []string{"reisepass", "passnummer", "passport"},
	}
	// deIDsDocGateContext is what a document number without a valid check
	// digit needs nearby.
	deIDsDocGateContext = deIDsContext{
		// Lower-case "pass" does not gate ("boarding pass"); the capitalised
		// noun "Pass" does (deIDsDocGated), as do "pass:" and "Pass-Nr.".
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

// deIDsICAOAlphabet reports whether c may appear in an ID card or passport
// serial number (PAuswV Anlage 3, PassV Anlage 11).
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

// deIDsICAOCheck returns the ICAO Doc 9303 check digit of s, or -1 if s holds
// another character.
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

// deIDsKVNRValid checks a KVNR: letter, eight digits, check digit. The letter
// becomes two digits (A=01), weights alternate 1, 2, digit sums are added,
// modulo 10 (KVDT rule 054).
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

// deIDsLANRValid checks the LANR check digit at position 7: digits 1-6 weighted
// 4, 9, 4, 9, 4, 9, and 10 minus the sum modulo 10 (KVDT rules 050 / 056).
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

// deIDsBSNRRegion reports whether kk is a KV region code: KVDT rule 162 plus
// the Bezirksstellen 89-91 from Anlage 1 of the Arztnummern-Richtlinie.
func deIDsBSNRRegion(kk int) bool {
	switch {
	case kk >= 1 && kk <= 3, kk >= 6 && kk <= 21, kk == 24, kk == 25, kk == 27,
		kk == 28, kk == 31, kk >= 37 && kk <= 73, kk >= 78 && kk <= 81, kk == 83,
		kk >= 85 && kk <= 91, kk >= 93 && kk <= 96, kk == 98, kk == 99:
		return true
	}
	return false
}

// deIDsBSNRValid checks a BSNR: nine digits led by a region code, or by 35
// (hospitals) or 74 (SAPV) plus a region code.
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

type deIDsDocKind uint8

const (
	deIDsKindNone deIDsDocKind = iota
	deIDsKindIDCard
	deIDsKindPassport
	deIDsKindKVNR
	deIDsKindLANR
	deIDsKindBSNR
	// deIDsKindDocument is an ID card or passport, not yet decided.
	deIDsKindDocument
)

type deIDsDocHit struct {
	deIDsSpan
	kind deIDsDocKind
}

type deIDsDocCandidate struct {
	kind  deIDsDocKind
	score float64
	gated bool // needs a context word of its kind
}

// deIDsDocPriority breaks a tie when no context word decides: the shape that
// defines a kind beats one that merely allows it.
var deIDsDocPriority = map[deIDsDocKind]int{
	deIDsKindKVNR:     0,
	deIDsKindLANR:     1,
	deIDsKindBSNR:     2,
	deIDsKindDocument: 3,
}

// deIDsMRZPassportRE finds the document number of passport MRZ line 2 (TD3).
// "D<<" is glued to the check digit, so deIDsTokens would see one long token.
var deIDsMRZPassportRE = regexp.MustCompile(`([0-9A-Z]{9}[0-9])D<<`)

// deIDsScanDocuments classifies every document and health-system token in text.
func deIDsScanDocuments(text, language string) []deIDsDocHit {
	var lower string
	var hits []deIDsDocHit
	urls := deIDsURLs(text)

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
		// A letter is required: all-digit serials are very rare, while
		// nine-digit numbers are often LANRs, BSNRs or foreign passports.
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
		// Provisional or replacement document: letter + 7 digits.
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
				// Only a gate word is near: eligible, ranked last.
				r = 2*deIDsContextWindow + 2
			}
			return r
		}
		return deIDsNoRank
	}

	// In a German-language request any document word opens the gate, since no
	// English recognizer runs there. Elsewhere only German gate words do, so
	// US_PASSPORT and IN_PASSPORT keep "passport number X12345678".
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

// deIDsGermanLanguage reports whether language is German ("de", "de-DE", ...).
func deIDsGermanLanguage(language string) bool {
	return language == "de" || strings.HasPrefix(language, "de-") || strings.HasPrefix(language, "de_")
}

// deIDsDocGated reports whether text[s:e] has a gate word near: one of
// deIDsDocGateContext, or the capitalised noun "Pass".
func deIDsDocGated(text, lower string, s, e int) bool {
	return deIDsHasContext(lower, s, e, deIDsDocGateContext) || deIDsCasedWordNear(text, s, e, "Pass")
}

// deIDsCasedWordNear reports whether w occurs, case-sensitive and as a whole
// word, within deIDsContextWindow bytes of text[s:e].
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

// deIDsRankLess reports whether rank a is closer than b; deIDsNoRank is farthest.
func deIDsRankLess(a, b int) bool {
	if a == deIDsNoRank {
		return false
	}
	return b == deIDsNoRank || a < b
}

func deIDsMinRank(a, b int) int {
	if deIDsRankLess(b, a) {
		return b
	}
	return a
}

// deIDsNewDocRecognizer builds a recognizer that keeps the tokens of kind.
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
func NewDEIDCardRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEIDCardRecognizer", "DE_ID_CARD", deIDsKindIDCard, deIDsIDCardContext)
}

// NewDEPassportRecognizer detects German Reisepass numbers (DE_PASSPORT).
func NewDEPassportRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEPassportRecognizer", "DE_PASSPORT", deIDsKindPassport, deIDsPassportContext)
}

// NewDEHealthInsuranceRecognizer detects the KVNR (DE_HEALTH_INSURANCE).
// Checksum-validated, so it needs no context.
func NewDEHealthInsuranceRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEHealthInsuranceRecognizer", "DE_HEALTH_INSURANCE", deIDsKindKVNR, deIDsKVNRContext)
}

// NewDELANRRecognizer detects the lebenslange Arztnummer (DE_LANR).
func NewDELANRRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DELANRRecognizer", "DE_LANR", deIDsKindLANR, deIDsLANRContext)
}

// NewDEBSNRRecognizer detects the Betriebsstättennummer (DE_BSNR).
func NewDEBSNRRecognizer() *deIDsRecognizer {
	return deIDsNewDocRecognizer("DEBSNRRecognizer", "DE_BSNR", deIDsKindBSNR, deIDsBSNRContext)
}
