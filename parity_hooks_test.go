package anonde

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

func TestParityHooks_ReachDefaultEngine(t *testing.T) {
	registered := map[string]bool{}
	for _, r := range DefaultAnalyzerEngine().Registry.All() {
		registered[r.Name()] = true
	}

	hooks := map[string]func() []analyzer.EntityRecognizer{
		"ParityDE":      recognizers.ParityDE,
		"ParityUKUS":    recognizers.ParityUKUS,
		"ParityIntlA":   recognizers.ParityIntlA,
		"ParityIntlB":   recognizers.ParityIntlB,
		"ParityGeneric": recognizers.ParityGeneric,
	}
	for hook, fn := range hooks {
		for _, r := range fn() {
			if !registered[r.Name()] {
				t.Errorf("%s returns %s, but the default engine does not register it", hook, r.Name())
			}
		}
	}
}

// Registry.Remove and name-based disable lists match on Name().
func TestPatternRecognizers_NamesUnique(t *testing.T) {
	seen := map[string]int{}
	for _, r := range patternRecognizers() {
		seen[r.Name()]++
	}
	for name, n := range seen {
		if n > 1 {
			t.Errorf("recognizer name %q registered %d times", name, n)
		}
	}
}
