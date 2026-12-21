package anonde

import (
	"testing"

	"github.com/anonde-io/anonde/analyzer"
	"github.com/anonde-io/anonde/analyzer/recognizers"
)

// TestParityHooks_ReachDefaultEngine proves every recognizer a per-region
// hook returns is registered in the default engine. Vacuous while the
// hooks return nil; it starts biting as soon as a hook returns something
// and patternRecognizers() stops appending it.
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

// TestPatternRecognizers_NamesUnique guards Name() uniqueness across the
// default engine. Registry.Remove and any name-based disable list match
// on Name(), so two recognizers sharing one would be removed together.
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
