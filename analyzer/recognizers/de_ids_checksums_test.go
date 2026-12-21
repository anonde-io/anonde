package recognizers

import (
	"fmt"
	"testing"
)

// Checksum vectors for the German identifiers in de_ids_*.go. Every value here is
// synthetic: the bodies were made up and the check digits computed by an
// independent reference implementation written from the cited specs (not by
// the code under test). None is a real person's or company's number.

func TestDEIDs_ICAOCheck(t *testing.T) {
	t.Parallel()
	cases := map[string]int{
		"CF7GH3K2M": 0,
		"LM2X4R7T9": 0,
		"T22K91770": 9,
		"CFG2H5J8K": 2,
		"R1T2V3W4X": 0,
		"M70004812": 0,
	}
	for body, want := range cases {
		if got := deIDsICAOCheck(body); got != want {
			t.Errorf("deIDsICAOCheck(%q) = %d, want %d", body, got, want)
		}
	}
	// Filler "<" counts as 0; any other character is rejected.
	if got, want := deIDsICAOCheck("CF7<<<<<<"), deIDsICAOCheck("CF7000000"); got != want {
		t.Errorf("filler: got %d, want %d", got, want)
	}
	if got := deIDsICAOCheck("CF7gh3K2M"); got != -1 {
		t.Errorf("lower-case input: got %d, want -1", got)
	}
}

func TestDEIDs_KVNRValid(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"Q482073154", "B904617285", "Z135792462", "M700048120"} {
		if !deIDsKVNRValid(v) {
			t.Errorf("deIDsKVNRValid(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"Q482073155", "B904617286", "Z135792463", "M700048121", "1482073154", "Q48207315", "Q4820731540", "q482073154"} {
		if deIDsKVNRValid(v) {
			t.Errorf("deIDsKVNRValid(%q) = true, want false", v)
		}
	}
}

func TestDEIDs_RVNRValid(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"65170892W538", "12010190X052", "43311275K491", "23050500A523"} {
		if !deIDsRVNRValid(v) {
			t.Errorf("deIDsRVNRValid(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"65170892W539", "12010190X053", "651708920538", "65170892W53", "65170892w538"} {
		if deIDsRVNRValid(v) {
			t.Errorf("deIDsRVNRValid(%q) = true, want false", v)
		}
	}
}

func TestDEIDs_LANRValid(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"381624401", "720059323", "104729858", "246813970"} {
		if !deIDsLANRValid(v) {
			t.Errorf("deIDsLANRValid(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"381624501", "720059423", "104729958", "246813070", "38162440", "38162440A"} {
		if deIDsLANRValid(v) {
			t.Errorf("deIDsLANRValid(%q) = true, want false", v)
		}
	}
}

func TestDEIDs_BSNRValid(t *testing.T) {
	t.Parallel()
	valid := []string{
		"381234500", // 38 Nordrhein
		"721234567", // 72 Berlin
		"019876543", // 01 Schleswig-Holstein
		"351712345", // 35 hospital + 17 Niedersachsen
		"741200063", // 74 SAPV + 12 Oldenburg
		"991234567", // 99 (KVDT rule 162)
	}
	for _, v := range valid {
		if !deIDsBSNRValid(v) {
			t.Errorf("deIDsBSNRValid(%q) = false, want true", v)
		}
	}
	invalid := []string{
		"041234567", // 04 is no region code
		"221234567", // 22 neither
		"001234567",
		"350412345", // 35 + 04
		"742212345", // 74 + 22
		"38123450",  // 8 digits
		"38123450A",
	}
	for _, v := range invalid {
		if deIDsBSNRValid(v) {
			t.Errorf("deIDsBSNRValid(%q) = true, want false", v)
		}
	}
}

func TestDEIDs_VATCheck(t *testing.T) {
	t.Parallel()
	cases := map[string]int{
		"27183946": 8,
		"31415926": 2,
		"80020034": 0,
		"11223344": 6,
	}
	for body, want := range cases {
		if got := deIDsISO7064Mod1110(body); got != want {
			t.Errorf("deIDsISO7064Mod1110(%q) = %d, want %d", body, got, want)
		}
	}
}

func TestDEIDs_FuehrerscheinCheck(t *testing.T) {
	t.Parallel()
	cases := map[string]byte{
		"Q217TKZ83": 'X',
		"J40M2RR7P": '1',
		"H905AB12C": '5',
		"K3L4M5N6P": '6',
	}
	for body, want := range cases {
		if got := deIDsFuehrerscheinCheck(body + "01"); got != want {
			t.Errorf("deIDsFuehrerscheinCheck(%q) = %q, want %q", body, got, want)
		}
	}
	if got := deIDsFuehrerscheinCheck("Q217tKZ8301"); got != 0 {
		t.Errorf("lower-case input: got %q, want 0", got)
	}
}

func TestDEIDs_TaxNumberShapes(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"2893081542177", "9181081542177", "1121081542177", "5133081542177", "289381542177", "3048815421770"} {
		if !deIDsTaxPrefixOK(v) {
			t.Errorf("deIDsTaxPrefixOK(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"6181081542177", "0181081542177", "1281081542177", "2581081542177", "2081081542177"} {
		if deIDsTaxPrefixOK(v) {
			t.Errorf("deIDsTaxPrefixOK(%q) = true, want false", v)
		}
	}
	for _, v := range []string{"93/815/42177", "181/815/42177", "133/8150/4217"} {
		if !deIDsTaxSlashOK(v) {
			t.Errorf("deIDsTaxSlashOK(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"93/8150/4217", "13/815/4217", "133/815/4217", "1/815/42177"} {
		if deIDsTaxSlashOK(v) {
			t.Errorf("deIDsTaxSlashOK(%q) = true, want false", v)
		}
	}
}

// TestDEIDs_OneCheckDigitPasses proves each mod-10 checksum accepts exactly
// one of the ten possible final digits for a spread of bodies, so a single
// changed check digit is always caught.
func TestDEIDs_OneCheckDigitPasses(t *testing.T) {
	t.Parallel()
	type scheme struct {
		name  string
		build func(i int, d byte) string
		valid func(string) bool
	}
	schemes := []scheme{
		{"KVNR", func(i int, d byte) string { return fmt.Sprintf("%c%08d%c", 'A'+i%26, i*7919%100000000, d) }, deIDsKVNRValid},
		{"RVNR", func(i int, d byte) string { return fmt.Sprintf("%08d%c%02d%c", i*104729%100000000, 'A'+i%26, i%100, d) }, deIDsRVNRValid},
		{"LANR", func(i int, d byte) string { return fmt.Sprintf("%06d%c%02d", i*7907%1000000, d, i%100) }, deIDsLANRValid},
		// VAT through the recognizer's finder: only a passing check digit
		// scores deIDsScoreValidated, so exactly one of the ten must.
		{"VAT", func(i int, d byte) string { return fmt.Sprintf("USt-IdNr. DE%08d%c", i*15485863%100000000, d) },
			func(s string) bool {
				sp := deIDsFindVAT(s)
				return len(sp) == 1 && sp[0].score == deIDsScoreValidated
			}},
	}
	for _, sc := range schemes {
		for i := 1; i <= 300; i++ {
			passing := 0
			for d := byte('0'); d <= '9'; d++ {
				if sc.valid(sc.build(i, d)) {
					passing++
				}
			}
			if passing != 1 {
				t.Fatalf("%s body %d: %d check digits pass, want exactly 1", sc.name, i, passing)
			}
		}
	}
}
