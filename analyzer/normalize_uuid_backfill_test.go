package analyzer

import (
	"reflect"
	"testing"
)

// TestBackfillFindings_KeptUUIDIsNotCoverage: the server leaves a UUID
// verbatim, so a kept UUID must not hide a shadow finding of another type
// under it. The shadow finding takes its bytes and the UUID keeps the
// rest; a shadow UUID fills only what nothing else covers.
func TestBackfillFindings_KeptUUIDIsNotCoverage(t *testing.T) {
	src := "Kowalczyk-cafebabe-7d1e-4b2a-9f3c-5e8d1a6b4c20 at 52.52, 13.40 ok"
	uuidAt := 10
	kept := []RecognizerResult{
		{Start: uuidAt, End: uuidAt + 36, EntityType: "UUID", Score: 0.3, RecognizerName: "UUIDRecognizer"},
		{Start: 50, End: 62, EntityType: "GEO_COORDINATES", Score: 0.3, RecognizerName: "GeoCoordinatesRecognizer"},
	}
	shadow := []RecognizerResult{
		// PERSON runs into the UUID: its bytes under the UUID come back.
		{Start: 0, End: uuidAt + 9, EntityType: "PERSON", Score: 0.25, RecognizerName: "ENAnomalyRecognizer"},
		// A number inside the coordinate pair.
		{Start: 57, End: 62, EntityType: "ID", Score: 0.4, RecognizerName: "Id"},
		// A shadow UUID over bytes the kept findings already hold: not added.
		{Start: uuidAt, End: uuidAt + 36, EntityType: "UUID", Score: 0.3, RecognizerName: "UUIDRecognizer"},
	}
	got := backfillFindings(src, append([]RecognizerResult(nil), kept...), shadow, true)
	var surf []string
	for _, r := range got {
		surf = append(surf, r.EntityType+":"+src[r.Start:r.End])
	}
	want := []string{
		"PERSON:Kowalczyk-cafebabe-",
		"UUID:7d1e-4b2a-9f3c-5e8d1a6b4c20",
		"GEO_COORDINATES:52.52, ",
		"ID:13.40",
	}
	if !reflect.DeepEqual(surf, want) {
		t.Fatalf("got %+q\nwant %+q", surf, want)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Start < got[i-1].End {
			t.Fatalf("overlap between %+v and %+v", got[i-1], got[i])
		}
	}
}
