package anonde

import (
	"context"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

func TestCryptoInsideURLOrSecret_DefaultEngine(t *testing.T) {
	eng := DefaultAnalyzerEngine()
	for name, addr := range map[string]string{
		"eth":        "0x742d35Cc6634C0532925a3b844Bc454e4438f44e",
		"btc_legacy": "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa",
		"btc_bech32": "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq",
		"nano":       "nano_3t6k35gi95xu6tergt6p69ck76ogmitsa8mnijtpxm9fkcm736xtoncuohr3",
	} {
		for _, tc := range []struct{ name, prefix, span, wantType string }{
			{"url", "see ", "https://pay.example.com/u/maxmueller/" + addr + "?ref=max-1984", "URL"},
			// "wallet" boosts CRYPTO above SECRET.
			{"secret_same_start", "wallet token=", addr + ".abcdefSECRETTAIL", "SECRET"},
			{"secret_inner", "wallet api_key=", "AbC9xQ7z-" + addr + "-Zz81kLm", "SECRET"},
			{"bare", "wallet ", addr, "CRYPTO"},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				text := tc.prefix + tc.span
				out, err := eng.Analyze(context.Background(), text, analyzer.AnalysisConfig{Language: "en", ScoreThreshold: 0.3, RemoveConflicts: true})
				if err != nil {
					t.Fatal(err)
				}
				if len(out) != 1 || out[0].EntityType != tc.wantType || text[out[0].Start:out[0].End] != tc.span {
					t.Errorf("want one %s over %q, got %+v", tc.wantType, tc.span, out)
				}
			})
		}
	}
}
