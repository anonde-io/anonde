package recognizers

import "regexp"

// UK postcode format, from three sources that agree on the shape:
//
//   - Universal Postal Union, addressing sheet "United Kingdom of Great Britain
//     and Northern Ireland" (upu.int, gbrEn.pdf): six formats AN NAA, ANN NAA,
//     AAN NAA, AANN NAA, ANA NAA, AANA NAA, plus the single exception GIR 0AA;
//     a one-character space separates outward and inward code.
//   - Education and Skills Funding Agency, ILR Specification Appendix C "Valid
//     postcode format" (assets.publishing.service.gov.uk): the inward code
//     never uses C, I, K, M, O or V.
//   - Home Office, "Bulk Data Transfer: additional validation for CAS upload",
//     section 3 (gov.uk): in the two-letter outward formats the second letter
//     is one of ABCDEFGHJKLMNOPQRSTUVWXY (not I, not Z).
//
// Royal Mail's PAF Programmers' Guide adds further per-position letter rules
// (first letter not Q/V/X, and so on). That guide was not reachable, so those
// rules are not applied: the extra precision would rest on an unverified
// source and could only cost recall.
//
// The space is optional because people type "SW1A1AA". Upper case only:
// lower-case letter-digit runs ("mp3 4th") are common in prose and the
// standard writes postcodes in capitals.
var ukusPostcodeRE = regexp.MustCompile(
	`\b(?:GIR ?0AA|[A-Z](?:\d{1,2}|[A-HJ-Y]\d{1,2}|\d[A-Z]|[A-HJ-Y]\d[A-Z]) ?\d[ABD-HJLNP-UW-Z]{2})\b`,
)

// ukusPostcodeCues gate the postcode. The format alone is a weak signal (it
// is a short alphanumeric shape), so a match must sit near an address word.
// English and German, because the recognizer runs for every language. Key
// names are split into words before matching ("Postal_Code", "PostalCode"
// read as "postal code"; see ukusHasCue); "postalcode" and "zipcode" cover
// the all-lower-case keys. ENG, SCT, WLS and NIR are the ISO 3166-2:GB codes
// of the four countries, which forms and exports use as the region field.
var ukusPostcodeCues = []string{
	// en
	"postcode", "postcodes", "post code", "postal code", "postal", "zip", "zip code", "zipcode",
	"postalcode",
	"address", "addresses", "addr", "delivery", "deliver to", "mailing", "shipping", "billing",
	"correspondence", "residence", "resident", "resides", "lives at", "located at", "location",
	"street", "st", "road", "rd", "lane", "ln", "avenue", "ave", "drive", "close", "crescent",
	"court", "terrace", "gardens", "square", "place", "way", "flat", "house", "apartment",
	"city", "town", "county", "uk", "united kingdom", "gb", "great britain", "england",
	"scotland", "wales", "northern ireland", "london", "eng", "sct", "wls", "nir",
	// de
	"adresse", "anschrift", "postanschrift", "postleitzahl", "plz", "wohnhaft", "wohnort",
	"großbritannien", "vereinigtes königreich", "schottland",
	// fr, es, it
	"code postal", "royaume-uni", "código postal", "codigo postal", "dirección", "direccion",
	"domicilio", "reino unido", "indirizzo", "regno unito",
}

// NewUKPostcodeRecognizer detects UK postcodes and emits POSTAL_CODE (the
// generic type every postal-code recognizer in anonde emits; Presidio's name
// is UK_POSTCODE, which the Presidio-compat layer aliases).
//
// Format-only, so the match is hard-gated on an address cue (see
// ukusPostcodeCues); the other items of a list that starts near a cue count
// too (ukusChainLists). Score 0.4, GLiNER's default threshold, so in other
// languages the postcode does not evict a wider NER span at or above that
// threshold. Two limits: in English the engine boost lifts it to 0.75,
// because USZipRecognizer supplies context keywords for POSTAL_CODE, and a
// wider span scored below 0.4 can still lose to it. Either way the wider span
// keeps its other bytes under its own type; only the postcode's bytes are
// labelled POSTAL_CODE.
func NewUKPostcodeRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "UKPostcodeRecognizer",
		entity:    "POSTAL_CODE",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusPostcodeRE, score: 0.4, cues: ukusPostcodeCues, chain: true},
		},
	}
}
