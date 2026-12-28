package anonde

import (
	"context"
	"strings"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/anonymizer"
)

const ethAddr = "0x742d35Cc6634C0532925a3b844Bc454e4438f44e"

func analyzeConflictFree(t *testing.T, text string) []analyzer.RecognizerResult {
	t.Helper()
	out, err := DefaultAnalyzerEngine().Analyze(context.Background(), text, analyzer.AnalysisConfig{Language: "en", ScoreThreshold: 0.3, RemoveConflicts: true})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The address is its own CRYPTO finding and the rest of the outer span is
// covered by findings of the outer type. Inside a URL another pattern finding
// wins its own bytes too: ITDriverLicenseRecognizer reads "maxmueller" as a
// licence, which leaves the lone "/" after it to the text.
func TestCryptoInsideURLOrSecret_DefaultEngine(t *testing.T) {
	for name, addr := range map[string]string{
		"eth":        ethAddr,
		"btc_legacy": "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa",
		"btc_bech32": "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq",
		"nano":       "nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3",
	} {
		for _, tc := range []struct{ name, prefix, span, outer string }{
			{"url", "see ", "https://pay.example.com/u/maxmueller/" + addr + "?ref=max-1984", "URL"},
			{"secret_same_start", "wallet token=", addr + ".abcdefSECRETTAIL", "SECRET"},
			{"secret_inner", "wallet api_key=", "AbC9xQ7z-" + addr + "-Zz81kLm", "SECRET"},
			{"bare", "wallet ", addr, ""},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				text := tc.prefix + tc.span
				pos, cryptos := len(tc.prefix), 0
				for _, r := range analyzeConflictFree(t, text) {
					switch {
					case r.EntityType == "CRYPTO" && text[r.Start:r.End] == addr:
						cryptos++
					case tc.outer == "URL" && r.EntityType == "IT_DRIVER_LICENSE" && text[r.Start:r.End] == "maxmueller":
					case r.EntityType != tc.outer:
						t.Errorf("unexpected %s over %q", r.EntityType, text[r.Start:r.End])
					}
					if gap := text[pos:r.Start]; r.Start < pos || (gap != "" && gap != "/") {
						t.Errorf("gap or overlap at %d: %q", pos, text[pos:])
					}
					pos = r.End
				}
				if cryptos != 1 || pos != len(text) {
					t.Errorf("want one CRYPTO over %q and %q fully covered, got %d CRYPTO, covered to %d", addr, tc.span, cryptos, pos)
				}
			})
		}
	}
}

// A later finding that outscores the URL must not bring the address back.
func TestCryptoInsideURL_LaterFindingKeepsAddressRedacted(t *testing.T) {
	text := "see https://pay.example.com/u/" + ethAddr + "?email=max.mueller@example.com"
	res, err := anonymizer.NewAnonymizerEngine().Anonymize(text, analyzeConflictFree(t, text), anonymizer.AnonymizerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{ethAddr, "pay.example.com", "max.mueller"} {
		if strings.Contains(res.Text, leak) {
			t.Errorf("%q leaks in %q", leak, res.Text)
		}
	}
}

// Leaving URLs as they are still redacts the address inside one.
func TestCryptoInsideURL_DetectOnlyURL(t *testing.T) {
	text := "see https://pay.example.com/u/" + ethAddr
	res, err := anonymizer.NewAnonymizerEngine().Anonymize(text, analyzeConflictFree(t, text), anonymizer.AnonymizerConfig{DetectOnlyTypes: map[string]bool{"URL": true}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "see https://pay.example.com/u/<CRYPTO>"; res.Text != want {
		t.Errorf("got %q, want %q", res.Text, want)
	}
}
