package presidiocompat

import (
	"reflect"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// engineView builds a fresh analyzer.AnalyzerEngine over the live registry
// and sets only its metrics. If AnalyzerEngine gains a field that the
// server's engine sets, the view would silently run without it; this test
// fails first, so the new field gets copied in engineView.
func TestEngineView_CopiesEveryEngineField(t *testing.T) {
	typ := reflect.TypeOf(analyzer.AnalyzerEngine{})
	var got []string
	for i := 0; i < typ.NumField(); i++ {
		got = append(got, typ.Field(i).Name)
	}
	want := []string{"Registry", "metrics"} // Registry is shared; metrics is per view
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("analyzer.AnalyzerEngine fields = %v, engineView handles %v: copy the new field into engineView, then update this list", got, want)
	}
}
