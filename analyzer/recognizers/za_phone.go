package recognizers

import "github.com/anonde-io/anonde/analyzer"

// South African telephone numbers.
//
// Source: ICASA Numbering Plan Regulations (Government Gazette), summarised by
// ITU-T E.164 country code +27: a national number is the trunk prefix 0 plus
// nine digits (0AB XXX XXXX); geographic area codes start 01-05, mobile ranges
// start 06, 07 and 08 (cellular parts of 08x), non-geographic services use 080
// (toll-free), 086 (sharecall / maximum-charge) and 087 (VoIP). In the
// international form +27 replaces the trunk 0.
//
// Gap-only recognizer. The existing generic recognizers already cover most
// South African numbers, measured on the default engine before this file was
// written (language "en", threshold 0.3):
//
//	covered  082 555 1234, 082-555-1234, 082.555.1234, (011) 555 1234,
//	         +27 82 555 1234, +27825551234, +27-82-555-1234   PhoneRecognizer
//	covered  0115551234, 0725551234 (bare 0 + 9 digits)       RomanianPhoneRecognizer
//	missing  082 555 12 34, 082 5551234, 0800 123 456, 0860 123 456
//	missing  +27 (0)82 555 1234, +27 (0) 11 555 1234, 0027 82 555 1234
//	partial  +27 82 555 12 34 (PhoneRecognizer stops at "+27 82 555 12")
//
// This recognizer fills only those gaps. It emits anonde's generic
// PHONE_NUMBER type, like the DE and RO phone recognizers, rather than
// Presidio's ZA_MOBILE_NUMBER / ZA_TELEPHONE_NUMBER split; the Presidio-compat
// layer aliases those names.
//
// Gating. The international forms anchored on +27 or 0027 are unambiguous and
// run context-free. The national grouping (0 + 9 digits with any spacing) and
// the bare 27 + 9 digits form collide with other ten- and eleven-digit
// identifiers, so they keep a match only next to a phone context word.
//
// Scores. The international tier scores 0.8, above PhoneRecognizer's 0.75, so
// on "+27 82 555 12 34" this recognizer's full span sorts ahead of
// PhoneRecognizer's shorter "+27 82 555 12" at the same start and the trailing
// digits stay covered (RemoveConflicts keeps the earlier-sorted span when the
// later one does not outscore it). Both emit PHONE_NUMBER and share the
// PHONE_NUMBER context boost, so the order holds with or without context.
//
// Context. ContextKeywords returns nil: the gate words below are used only by
// this recognizer's own RequireContext gate and are NOT added to the engine's
// shared PHONE_NUMBER boost list, so the scores of existing phone findings do
// not change. A gated match still receives the shared boost when its gate word
// is also a shared phone word (phone, tel, mobile, cell, fax, contact, call).
func NewZAPhoneRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "ZAPhoneRecognizer",
		entity:    "PHONE_NUMBER",
		languages: []string{"*"},
		context: []string{
			// English.
			"phone", "telephone", "tel", "mobile", "cell", "cellphone",
			"cell phone", "fax", "contact", "call", "whatsapp", "sms",
			"landline",
			// Afrikaans.
			"telefoon", "selfoon", "foon", "faks", "selnommer",
		},
	}
	// The digit run after the area code: seven digits, each optionally
	// preceded by one space, dot or hyphen (covers 3-4, 3-2-2, 4-3 and
	// unbroken groupings). Newlines and tabs never join digits.
	const tail = `(?:[ .\-]?\d){7}\b`
	r.tiers = []intlbTierSpec{
		// International: +27 or 0027, optional "(0)" trunk marker.
		intlbTier(r, [][2]any{
			{`\+27[ .\-]?(?:\(0\)[ .\-]?)?[1-8]\d` + tail, 0.8},
			{`\b00[ .\-]?27[ .\-]?(?:\(0\)[ .\-]?)?[1-8]\d` + tail, 0.8},
		}, nil, nil, false),
		// National 0AB + 7 digits, and 27AB + 7 digits without the "+":
		// format-only, so context-gated.
		intlbTier(r, [][2]any{
			{`\b0[1-8]\d` + tail, 0.6},
			{`\b27[ .\-]?[1-8]\d` + tail, 0.6},
		}, nil, nil, true),
	}
	return intlbGuarded{&intlbBoostlessRecognizer{r}}
}

// intlbBoostlessRecognizer hides a recognizer's ContextKeywords from the
// engine's context boost while keeping them for its own RequireContext gate.
// Used where the entity type (PHONE_NUMBER) is shared with existing
// recognizers whose scores these recognizers must not change.
type intlbBoostlessRecognizer struct{ *intlbTieredRecognizer }

// ContextKeywords returns nil: see NewZAPhoneRecognizer.
func (r *intlbBoostlessRecognizer) ContextKeywords() map[string][]string { return nil }
