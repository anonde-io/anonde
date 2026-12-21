package recognizers

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// TestValidatedStructuredAllowlist_NamesMatchConstructors guards the
// validated-structured carve-out in analyzer/result.go: it instantiates each of
// the checksum/validator-backed recognizers via its real constructor and
// asserts the resulting Name() is on the carve-out allowlist
// (analyzer.IsValidatedStructuredName).
//
// The allowlist keys must be Name() values, not entity types. A prior revision
// keyed the map on entity types while findings carry Name(), so 16/17 entries
// silently never matched and the carve-out was a dead no-op. Pinning the
// allowlist to live Name() values here catches a rename or wrong string at test
// time instead of quietly disabling the precision fix in production.
func TestValidatedStructuredAllowlist_NamesMatchConstructors(t *testing.T) {
	// Each entry constructs the real recognizer; .Name() is the exact value a
	// finding's RecognizerName carries, which is what the carve-out keys off.
	recs := []analyzer.EntityRecognizer{
		NewAUTFNRecognizer(),
		NewAUABNRecognizer(),
		NewAUACNRecognizer(),
		NewAUMedicareRecognizer(),
		NewINAadhaarRecognizer(),
		NewINPANRecognizer(),
		NewESNIFRecognizer(),
		NewESNIERecognizer(),
		NewITFiscalCodeRecognizer(),
		NewITVATCodeRecognizer(),
		NewPLPESELRecognizer(),
		NewFIPersonalIdentityCodeRecognizer(),
		NewKRRRNRecognizer(),
		NewSGNRICRecognizer(),
		NewUKNHSRecognizer(),
		NewDESteuerIDRecognizer(),
		NewISINRecognizer(),
		NewUSNPIRecognizer(),
		NewUSDEARecognizer(),
		NewUSMBIRecognizer(),
	}
	for _, c := range validatedParityCases() {
		recs = append(recs, c.rec)
	}

	seen := make(map[string]bool, len(recs))
	for _, r := range recs {
		name := r.Name()
		if seen[name] {
			t.Errorf("duplicate Name() %q in the constructor set", name)
		}
		seen[name] = true
		if !analyzer.IsValidatedStructuredName(name) {
			t.Errorf("recognizer Name()=%q is NOT on the validated-structured allowlist — "+
				"the carve-out is a silent no-op for it (keys must be Name() values, not entity types)", name)
		}
	}

	// No stray keys: the allowlist must contain exactly the constructed set, so
	// a leftover entity-type key (the original bug shape) can't linger.
	if got := analyzer.ValidatedStructuredRecognizerCount(); got != len(seen) {
		t.Errorf("validated-structured allowlist has %d keys but %d distinct constructed Name()s — "+
			"stray or missing key (possible leftover entity-type key)", got, len(seen))
	}
}

// validatedParityCase is one recognizer added for Presidio parity on the allowlist,
// with a carrier text that holds a synthetic value of its format. The value
// is written with '?' at its check positions; filling them over alphabet
// must give exactly one value the recognizer reports.
type validatedParityCase struct {
	rec      analyzer.EntityRecognizer
	lang     string
	text     string // carrier; the value is the part from the first '?' back to start
	start    int    // byte offset of the value in text
	alphabet string
}

func validatedParityCases() []validatedParityCase {
	const digits = "0123456789"
	mk := func(rec analyzer.EntityRecognizer, lang, prefix, value, suffix, alphabet string) validatedParityCase {
		return validatedParityCase{rec: rec, lang: lang, text: prefix + value + suffix, start: len(prefix), alphabet: alphabet}
	}
	// Bodies are synthetic (made up, not a published example number); only
	// the check positions vary here.
	return []validatedParityCase{
		mk(NewDESocialSecurityRecognizer(), "de", "Rentenversicherungsnummer ", "65 170892 W 53?", " liegt vor.", digits),
		mk(NewDEHealthInsuranceRecognizer(), "de", "Versichertennummer: ", "Q48207315?", " liegt vor.", digits),
		mk(NewDELANRRecognizer(), "de", "LANR ", "381624?01", " liegt vor.", digits),
		mk(NewUSABARoutingRecognizer(), "en", "Routing number: ", "01917400?", " for the wire.", digits),
		mk(NewCASINRecognizer(), "en", "SIN ", "712 345 67?", " on file.", digits),
		mk(NewSEPersonnummerRecognizer(), "sv", "Personnummer ", "460977-512?", " finns.", digits),
		mk(NewSEOrganisationsnummerRecognizer(), "sv", "Organisationsnummer ", "556123-456?", " finns.", digits),
		mk(NewTRNationalIDRecognizer(), "tr", "T.C. Kimlik No: ", "234567891??", " kayıtlı.", digits),
		mk(NewTHTNINRecognizer(), "en", "Thai ID ", "310100123456?", " on file.", digits),
		mk(NewINGSTINRecognizer(), "en", "GSTIN ", "27ABCPK1234F1Z?", " on file.", digits+"ABCDEFGHIJKLMNOPQRSTUVWXYZ"),
		mk(NewZAIDNumberRecognizer(), "en", "ID number: ", "950101014708?", " on file.", digits),
		mk(NewZAIncomeTaxNumberRecognizer(), "en", "SARS tax reference ", "012345678?", " on file.", digits),
	}
}

// TestValidatedStructuredAllowlist_ParityRecognizersDropOnCheckFailure proves
// the membership rule for every recognizer added for Presidio parity to
// the allowlist: a finding exists only for a value that passes the check.
// For each one, every fill of the check positions is run through the
// recognizer; exactly one fill is reported, and no other fill yields a
// finding of any score.
func TestValidatedStructuredAllowlist_ParityRecognizersDropOnCheckFailure(t *testing.T) {
	ctx := context.Background()
	for _, c := range validatedParityCases() {
		c := c
		t.Run(c.rec.Name(), func(t *testing.T) {
			var holes []int
			for i := c.start; i < len(c.text); i++ {
				if c.text[i] == '?' {
					holes = append(holes, i)
				}
			}
			if len(holes) == 0 {
				t.Fatal("case has no check position")
			}
			end := holes[len(holes)-1] + 1
			total, found := 1, 0
			for range holes {
				total *= len(c.alphabet)
			}
			var valid string
			for n := 0; n < total; n++ {
				b := []byte(c.text)
				k := n
				for _, h := range holes {
					b[h] = c.alphabet[k%len(c.alphabet)]
					k /= len(c.alphabet)
				}
				text := string(b)
				res, err := c.rec.Analyze(ctx, text, nil, c.lang)
				if err != nil {
					t.Fatalf("%q: %v", text, err)
				}
				hit := false
				for _, r := range res {
					if r.Start < end && r.End > c.start {
						hit = true
					}
				}
				if hit {
					found++
					valid = text[c.start:end]
				}
			}
			if found != 1 {
				t.Fatalf("%d of %d fills of %q reported, want exactly 1: the recognizer does not drop a value whose check fails, so it does not qualify for the allowlist",
					found, total, c.text[c.start:end])
			}
			if strings.ContainsRune(valid, '?') {
				t.Fatalf("reported value %q still holds a placeholder", valid)
			}
		})
	}
}
