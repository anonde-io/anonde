package anonde

import "testing"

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
