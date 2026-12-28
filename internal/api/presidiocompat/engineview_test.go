package presidiocompat

import (
	"reflect"
	"testing"

	"github.com/anonde-io/anonde/analyzer"
)

// engineView builds an engine over the live registry with only metrics set. This test
// fails when AnalyzerEngine gains a field the server sets, so copy it in here.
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
