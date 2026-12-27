package recognizers

import "github.com/anonde-io/anonde/analyzer"

// NewZAPhoneRecognizer detects South African phone numbers as PHONE_NUMBER,
// filling gaps the generic phone recognizers miss ("082 555 12 34",
// "+27 (0)82 555 1234", "0027 82 555 1234").
//
// Source: ICASA Numbering Plan Regulations; +27 replaces the trunk 0.
//
// The +27 / 0027 forms are unambiguous and context-free. The national 0 + 9
// digit and bare 27 forms collide with other IDs, so they need a phone word.
// The international tier scores 0.8, above PhoneRecognizer's 0.75, so on
// "+27 82 555 12 34" its full span wins and no trailing digits are left out.
//
// ContextKeywords returns nil so these gate words do not change the scores of
// existing phone findings.
func NewZAPhoneRecognizer() analyzer.EntityRecognizer {
	r := &intlbTieredRecognizer{
		name:      "ZAPhoneRecognizer",
		entity:    "PHONE_NUMBER",
		languages: []string{"*"},
		context: []string{
			"phone", "telephone", "tel", "mobile", "cell", "cellphone",
			"cell phone", "fax", "contact", "call", "whatsapp", "sms",
			"landline",
			"telefoon", "selfoon", "foon", "faks", "selnommer",
		},
	}
	// Seven digits after the area code, each optionally preceded by one space,
	// dot or hyphen. Newlines and tabs never join digits.
	const tail = `(?:[ .\-]?\d){7}\b`
	r.tiers = []intlbTierSpec{
		intlbTier(r, [][2]any{
			{`\+27[ .\-]?(?:\(0\)[ .\-]?)?[1-8]\d` + tail, 0.8},
			{`\b00[ .\-]?27[ .\-]?(?:\(0\)[ .\-]?)?[1-8]\d` + tail, 0.8},
		}, nil, nil, false),
		intlbTier(r, [][2]any{
			{`\b0[1-8]\d` + tail, 0.6},
			{`\b27[ .\-]?[1-8]\d` + tail, 0.6},
		}, nil, nil, true),
	}
	return intlbGuarded{&intlbBoostlessRecognizer{r}}
}

// intlbBoostlessRecognizer hides ContextKeywords from the engine's PHONE_NUMBER boost
// but keeps them for its own gate.
type intlbBoostlessRecognizer struct{ *intlbTieredRecognizer }

func (r *intlbBoostlessRecognizer) ContextKeywords() map[string][]string { return nil }
