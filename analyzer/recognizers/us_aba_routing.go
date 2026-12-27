package recognizers

import (
	"regexp"
	"strings"
)

// ABA routing transit number (RTN): 9 digits, XXXXYYYYC, optionally hyphenated 4-4-1
// ("0110-0000-9"; each hyphen independent, as Microsoft Purview; Presidio needs both or neither).
//
//   - Prefix: Regulation CC, 12 CFR 229 Appendix A (00-12 Federal Reserve districts, +20
//     for thrifts: 21-32). 61-72 and 80 come from Microsoft Purview's ABA definition,
//     as the ABA Routing Number Policy PDF was unreachable.
//   - Check digit: modulus 10, weights 3-7-1 (Nacha Operating Rules, Appendix Three).
var ukusABARE = regexp.MustCompile(`\b\d{4}-?\d{4}-?\d\b`)

// ukusABACues gate the match: the checksum passes one random 9-digit number in ten,
// so a routing cue must be nearby.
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
// Checksum-validated, so it runs for every language, but the bare surface still needs a
// cue. Score 1.0 beats every bare-digit recognizer; it only ties AUTFNRecognizer on a
// number passing both checksums, and both cover the same span.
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
