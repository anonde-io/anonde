package recognizers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestEmailRecognizer(t *testing.T) {
	rec := recognizers.NewEmailRecognizer()
	results, _ := rec.Analyze(context.Background(), "contact me at foo@bar.com please", nil, "en")
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].EntityType != "EMAIL_ADDRESS" {
		t.Errorf("unexpected entity type %q", results[0].EntityType)
	}
}

func TestCreditCardLuhn(t *testing.T) {
	rec := recognizers.NewCreditCardRecognizer()
	results, _ := rec.Analyze(context.Background(), "my card is 4111111111111111 ok", nil, "en")
	if len(results) != 1 {
		t.Fatalf("expected 1, got %d", len(results))
	}
	if results[0].Score != 1.0 {
		t.Errorf("expected score 1.0 (Luhn pass), got %.2f", results[0].Score)
	}
}

func TestIBANValid(t *testing.T) {
	rec := recognizers.NewIBANRecognizer()
	results, _ := rec.Analyze(context.Background(), "GB29NWBK60161331926819", nil, "en")
	if len(results) != 1 {
		t.Fatalf("expected 1, got %d", len(results))
	}
	if results[0].Score != 1.0 {
		t.Errorf("expected score 1.0 for valid IBAN, got %.2f", results[0].Score)
	}
}

// IBANs in these tests are published example vectors or synthetic.
func TestIBANGroupedPrintFormat(t *testing.T) {
	rec := recognizers.NewIBANRecognizer()
	tests := []struct {
		name  string
		text  string
		want  string // exact surviving span; "" means no finding
		score float64
	}{
		{"DE grouped", "on account DE89 3704 0044 0532 0130 00. Thanks", "DE89 3704 0044 0532 0130 00", 1.0},
		{"GB grouped", "pay GB29 NWBK 6016 1331 9268 19 today", "GB29 NWBK 6016 1331 9268 19", 1.0},
		{"NO grouped (shortest, 15)", "NO93 8601 1117 947", "NO93 8601 1117 947", 1.0},
		{"DE unspaced unchanged", "DE89370400440532013000", "DE89370400440532013000", 1.0},
		{"trailing currency trimmed", "DE89 3704 0044 0532 0130 00 EUR due", "DE89 3704 0044 0532 0130 00", 1.0},
		{"trailing digit group trimmed", "DE89 3704 0044 0532 0130 00 1234", "DE89 3704 0044 0532 0130 00", 1.0},
		{"bad checksum falls back", "DE00 3704 0044 0532 0130 00", "DE00 3704 0044 0532 0130 00", 0.5},
		{"too short grouped", "AB12 CDEF GHIJ", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, _ := rec.Analyze(context.Background(), tt.text, nil, "en")
			if tt.want == "" {
				if len(results) != 0 {
					t.Fatalf("expected no finding, got %q", tt.text[results[0].Start:results[0].End])
				}
				return
			}
			if len(results) != 1 {
				t.Fatalf("expected 1 finding, got %d", len(results))
			}
			if got := tt.text[results[0].Start:results[0].End]; got != tt.want {
				t.Errorf("span = %q, want %q", got, tt.want)
			}
			if results[0].Score != tt.score {
				t.Errorf("score = %.2f, want %.2f", results[0].Score, tt.score)
			}
		})
	}
}

func TestIBANSeparatorsAndCase(t *testing.T) {
	rec := recognizers.NewIBANRecognizer()
	tests := []struct {
		name  string
		text  string
		want  string // exact surviving span; "" means no finding
		score float64
	}{
		{"DE no-break spaces", "acct DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000.", "DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000", 1.0},
		{"FR narrow no-break spaces", "FR14\u202f2004\u202f1010\u202f0505\u202f0001\u202f3M02\u202f606 ok", "FR14\u202f2004\u202f1010\u202f0505\u202f0001\u202f3M02\u202f606", 1.0},
		{"no-break bad checksum falls back", "DE00\u00a03704\u00a00044\u00a00532\u00a00130\u00a000", "DE00\u00a03704\u00a00044\u00a00532\u00a00130\u00a000", 0.5},
		{"DE hyphens", "acct DE89-3704-0044-0532-0130-00.", "DE89-3704-0044-0532-0130-00", 1.0},
		{"GB hyphens", "GB29-NWBK-6016-1331-9268-19", "GB29-NWBK-6016-1331-9268-19", 1.0},
		{"DE lowercase grouped", "account de89 3704 0044 0532 0130 00 please", "de89 3704 0044 0532 0130 00", 1.0},
		{"DE lowercase unspaced", "iban: de89370400440532013000", "de89370400440532013000", 1.0},
		{"GB lowercase hyphens", "gb29-nwbk-6016-1331-9268-19", "gb29-nwbk-6016-1331-9268-19", 1.0},
		{"mixed case", "De89 3704 0044 0532 0130 00", "De89 3704 0044 0532 0130 00", 1.0},
		{"lowercase trailing word trimmed", "de89 3704 0044 0532 0130 00 due today", "de89 3704 0044 0532 0130 00", 1.0},
		{"hyphen bad checksum", "DE00-3704-0044-0532-0130-00", "", 0},
		{"lowercase bad checksum", "de00 3704 0044 0532 0130 00", "", 0},
		{"lowercase wrong country length", "de6537040044053201300012", "", 0},
		{"licence key shape", "key AB12-CDEF-GHIJ-KLMN-OPQR", "", 0},
		{"uppercase wrong country length unchanged", "DE6537040044053201300012", "DE6537040044053201300012", 1.0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, _ := rec.Analyze(context.Background(), tt.text, nil, "en")
			if tt.want == "" {
				if len(results) != 0 {
					t.Fatalf("expected no finding, got %q", tt.text[results[0].Start:results[0].End])
				}
				return
			}
			if len(results) != 1 {
				t.Fatalf("expected 1 finding, got %d", len(results))
			}
			if got := tt.text[results[0].Start:results[0].End]; got != tt.want {
				t.Errorf("span = %q, want %q", got, tt.want)
			}
			if results[0].Score != tt.score {
				t.Errorf("score = %.2f, want %.2f", results[0].Score, tt.score)
			}
		})
	}
}

func TestSSNRecognizer(t *testing.T) {
	rec := recognizers.NewUSSocialSecurityRecognizer()
	tests := []struct {
		text  string
		count int
	}{
		{"SSN: 123-45-6789", 1},
		{"invalid: 000-45-6789", 0}, // area 000 invalid
		{"invalid: 666-45-6789", 0}, // area 666 invalid
		{"invalid: 123-00-6789", 0}, // group 00 invalid
		{"invalid: 123-45-0000", 0}, // serial 0000 invalid
	}
	for _, tt := range tests {
		results, _ := rec.Analyze(context.Background(), tt.text, nil, "en")
		if len(results) != tt.count {
			t.Errorf("%q: expected %d, got %d", tt.text, tt.count, len(results))
		}
	}
}

func TestIPAddressRecognizer(t *testing.T) {
	rec := recognizers.NewIPAddressRecognizer()
	results, _ := rec.Analyze(context.Background(), "server at 192.168.1.1 and 10.0.0.1", nil, "en")
	if len(results) != 2 {
		t.Errorf("expected 2, got %d", len(results))
	}
}

func TestCryptoRecognizer(t *testing.T) {
	rec := recognizers.NewCryptoRecognizer()
	results, _ := rec.Analyze(context.Background(), "wallet 1BvBMSEYstWetqTFn5Au4m4GFg7xJaNVN2", nil, "en")
	if len(results) != 1 {
		t.Errorf("expected 1, got %d", len(results))
	}
}

func TestCryptoRecognizerNano(t *testing.T) {
	rec := recognizers.NewCryptoRecognizer()
	for _, tc := range []struct {
		text  string
		want  []string
		score float64
	}{
		{"pay nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3 in XNO",
			[]string{"nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3"}, 1.0},
		{"burn nano_1111111111111111111111111111111111111111111111111111hifc8npp.",
			[]string{"nano_1111111111111111111111111111111111111111111111111111hifc8npp"}, 1.0},
		{"legacy xrb_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3",
			[]string{"xrb_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3"}, 1.0},
		// last checksum character changed: most likely a typo in a real
		// address, so it is still redacted, at a lower score
		{"nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr4",
			[]string{"nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr4"}, 0.85},
		// padding bits set: not an address
		{"nano_4t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3", nil, 0},
	} {
		results, err := rec.Analyze(context.Background(), tc.text, nil, "en")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range results {
			got = append(got, tc.text[r.Start:r.End])
			if r.Score != tc.score || r.EntityType != "CRYPTO" {
				t.Errorf("%q: got score %v entity %s, want score %v", tc.text, r.Score, r.EntityType, tc.score)
			}
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%q: got %v, want %v", tc.text, got, tc.want)
		}
	}
}

// TestCryptoRecognizerNanoNoEditorBoost checks that "nano" (the editor) on a
// nearby line is not a context keyword, so it cannot boost an ETH-looking
// fragment of a secret above SECRET.
func TestCryptoRecognizerNanoNoEditorBoost(t *testing.T) {
	for _, kw := range recognizers.NewCryptoRecognizer().ContextKeywords()["CRYPTO"] {
		if kw == "nano" || kw == "xno" {
			t.Errorf("context keyword %q boosts unrelated matches", kw)
		}
	}
}
