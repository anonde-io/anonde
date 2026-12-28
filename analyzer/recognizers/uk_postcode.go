package recognizers

import "regexp"

// UK postcode: UPU addressing sheet formats plus GIR 0AA; ESFA ILR Appendix C bars C, I, K,
// M, O, V from the inward code; Home Office BDT section 3 bars I and Z as second area letter.
// Space optional (also a no-break space, as web pages write it), upper case only
// (lower-case runs like "mp3 4th" are common in prose).
var ukusPostcodeRE = regexp.MustCompile(
	`\b(?:GIR` + ukusSpace + `0AA|[A-Z](?:\d{1,2}|[A-HJ-Y]\d{1,2}|\d[A-Z]|[A-HJ-Y]\d[A-Z])` + ukusSpace + `\d[ABD-HJLNP-UW-Z]{2})\b`,
)

// ukusPostcodeCues gate the postcode: the format alone is weak, so a match must sit near
// an address word. Keys are split into words (see ukusHasCue); ENG, SCT, WLS and NIR
// are the ISO 3166-2:GB region codes.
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

// NewUKPostcodeRecognizer detects UK postcodes and emits the generic POSTAL_CODE
// (Presidio's UK_POSTCODE is aliased by the compat layer). Hard-gated on an address cue,
// with list items chained (ukusChainLists). Score 0.4 is GLiNER's default threshold, so
// outside English it does not evict a wider NER span at or above it. In English the
// engine boost lifts it to 0.75 (USZipRecognizer's keywords), so a wider span scored
// below 0.75 can lose to it; that span keeps its other bytes.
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
