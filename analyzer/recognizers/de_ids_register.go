package recognizers

import "regexp"

// Handelsregisternummer (DE_HANDELSREGISTER).
//
// Source: Handelsregisterverordnung (HRV).
//
//   - § 3: the register has two divisions, A (sole traders, OHG, KG, EWIV)
//     and B (AG, SE, KGaA, GmbH, mutual insurers).
//     https://www.gesetze-im-internet.de/hdlregvfg/__3.html
//   - § 13 Abs. 1: each entity is entered under a number running within its
//     division (Registerblatt); § 13 Abs. 2: a court keeping the register for
//     several districts may number them separately, told apart by an
//     Ortskennzeichen. https://www.gesetze-im-internet.de/hdlregvfg/__13.html
//
// The number is cited with its division, "HRA 12345" / "HRB 12345". One
// trailing " B" is kept in the span: Berlin register numbers carry it as
// their Ortskennzeichen ("HRB 12345 B"; known from practice, the HRV text
// does not spell the suffixes out). Other suffixes are not matched, which
// leaves at most the suffix visible. "HR B 12345" with an inner space is not
// accepted, because "HR B 123" also has the shape of a vehicle plate.
//
// An HRA entry of a sole trader (Einzelkaufmann) identifies a natural person.
//
// Gating: the HRA/HRB prefix anchors the match, and a context word must be
// near (plan §2.3: format-only recognizers need context). The context list is
// broad (court, register and legal-form words), since the anchor already
// carries most of the precision.

var deIDsHandelsregisterRE = regexp.MustCompile(`HR[AB] ?(?:Nr\.? ?)?\d{1,6}(?: B)?`)

var deIDsHandelsregisterContext = deIDsContext{
	words: []string{
		"gmbh", "ag", "kg", "ug", "ohg", "kgaa", "se", "e.k", "e. k", "ek", "mbh", "sitz",
		"hr-nr", "commercial register", "trade register", "register court", "registry court", "companies register",
	},
	stems: []string{"handelsregister", "registergericht", "amtsgericht", "registernummer", "register-nr", "registerblatt", "eingetragen"},
}

func deIDsFindHandelsregister(text string) []deIDsSpan {
	var out []deIDsSpan
	var lower string
	for _, m := range deIDsHandelsregisterRE.FindAllStringIndex(text, -1) {
		if !deIDsIsolated(text, m[0], m[1]) {
			continue
		}
		if lower == "" {
			lower = deIDsLower(text)
		}
		if deIDsHasContext(lower, m[0], m[1], deIDsHandelsregisterContext) {
			out = append(out, deIDsSpan{m[0], m[1], deIDsScoreContext})
		}
	}
	return out
}

// NewDEHandelsregisterRecognizer detects commercial register numbers
// (DE_HANDELSREGISTER). Anchored on HRA/HRB and gated on a context word.
func NewDEHandelsregisterRecognizer() *deIDsRecognizer {
	return &deIDsRecognizer{
		name:   "DEHandelsregisterRecognizer",
		entity: "DE_HANDELSREGISTER",
		ctx:    deIDsHandelsregisterContext,
		find:   deIDsFindHandelsregister,
	}
}
