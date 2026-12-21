package recognizers

import (
	"regexp"
	"strings"
)

// ABA routing transit number (RTN): 9 digits, XXXXYYYYC.
//
//   - Federal Reserve Regulation CC, 12 CFR part 229, Appendix A: the first
//     four digits are the Federal Reserve routing symbol; "the first two
//     digits of the routing number identify the Federal Reserve District"
//     (01-12), and "adding 2 to the first digit denotes a thrift
//     institution" (21-32).
//   - ABA Routing Number Policy (published by the registrar, LexisNexis Risk
//     Solutions): 00 is the US Government, 61-72 are Electronic Transaction
//     Identifiers (district + 60), 80 is traveler's checks. The policy PDF
//     was not reachable from this environment. The full range list (00-12,
//     21-32, 61-72, 80) is taken from Microsoft Purview's "ABA Routing Number
//     entity definition" (learn.microsoft.com), which states it as the
//     pattern; it is not read from the policy itself.
//   - Check digit (Nacha Operating Rules, Appendix Three, field "Check
//     Digit"): modulus 10 with weights 3, 7, 1 repeating, so the weighted sum
//     of all nine digits is a multiple of 10. The rules are not public; the
//     arithmetic matches Apache Commons Validator's ABANumberCheckDigit and
//     Presidio's aba_routing_recognizer.
//
// Shapes: 9 digits, optionally hyphenated 4-4-1 ("0110-0000-9"). Microsoft
// Purview's ABA definition accepts each hyphen independently; Presidio only
// accepts both or neither.
var ukusABARE = regexp.MustCompile(`\b\d{4}-?\d{4}-?\d\b`)

// ukusABACues gate the match. The checksum passes one random 9-digit number
// in ten and the prefix check about four in ten, so the checksum alone would
// flood every 9-digit number; a routing cue must be nearby.
var ukusABACues = []string{
	// en
	"aba", "aba number", "routing", "routing number", "routing no", "routing #", "rtn",
	"routing transit", "transit number", "abarouting", "abaroutingnumber", "bankrouting",
	"bankroutingnumber", "ach routing", "wire routing",
	// de
	"routingnummer", "routing-nummer", "aba-nummer", "aba-routingnummer",
}

// ukusABAPrefixValid reports whether the first two digits are an assigned
// range: 00, 01-12, 21-32, 61-72 or 80.
func ukusABAPrefixValid(s string) bool {
	p := int(s[0]-'0')*10 + int(s[1]-'0')
	switch {
	case p <= 12:
		return true
	case p >= 21 && p <= 32:
		return true
	case p >= 61 && p <= 72:
		return true
	default:
		return p == 80
	}
}

// ukusABAChecksum is the 3-7-1 modulus-10 check over all nine digits.
func ukusABAChecksum(s string) bool {
	weights := [9]int{3, 7, 1, 3, 7, 1, 3, 7, 1}
	sum := 0
	for i := 0; i < 9; i++ {
		sum += int(s[i]-'0') * weights[i]
	}
	return sum%10 == 0
}

// ukusABAValid strips the hyphens of the 4-4-1 form and checks length,
// digits, prefix range and checksum.
func ukusABAValid(s string) bool {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 9 || !digitsOnly(s) {
		return false
	}
	return ukusABAPrefixValid(s) && ukusABAChecksum(s)
}

// NewUSABARoutingRecognizer detects ABA routing numbers (ABA_ROUTING_NUMBER).
//
// Checksum-validated, so it runs for every language ("*") per the parity
// plan; the bare 9-digit surface still needs a routing cue. Score 1.0,
// matching the other checksum recognizers: it beats every bare-digit
// recognizer that also matches nine digits (USBankRecognizer 0.3/0.65,
// USDriverLicenseRecognizer 0.6/0.95, UKPassportRecognizer 0.8). The one
// exact tie left is AUTFNRecognizer (1.0) on a number that passes both the
// ABA and the TFN checksum (about one in eleven ABA-valid numbers); both
// findings cover the same span, so either label redacts it.
func NewUSABARoutingRecognizer() *ukusRecognizer {
	return &ukusRecognizer{
		name:      "USABARoutingRecognizer",
		entity:    "ABA_ROUTING_NUMBER",
		languages: []string{"*"},
		patterns: []ukusPattern{
			{re: ukusABARE, score: 1.0, cues: ukusABACues},
		},
		valid: ukusABAValid,
	}
}
