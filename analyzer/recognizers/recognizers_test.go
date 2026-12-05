package recognizers_test

import (
	"context"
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
