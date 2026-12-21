package telemetry

import (
	"testing"
	"time"

	"github.com/anonde-io/anonde/internal/metrics"
)

// entityRecorder keeps every EntityDetected call, standing in for the
// local Prometheus recorder.
type entityRecorder struct {
	metrics.Recorder
	types []string
}

func (r *entityRecorder) EntityDetected(entityType, _ string, _ float64) {
	r.types = append(r.types, entityType)
}

// TestWrapRecorderCustom_BucketsCustomRecognizers: a config-file
// recognizer's findings reach the heartbeat as CUSTOM, whatever type they
// carry (even a built-in name), while the local recorder keeps the real
// type.
func TestWrapRecorderCustom_BucketsCustomRecognizers(t *testing.T) {
	c := NewCollector()
	local := &entityRecorder{Recorder: metrics.NewNoop()}
	rec := WrapRecorderCustom(local, c, map[string]bool{"Acme project": true, "Staff mail": true})

	rec.EntityDetected("ACME_PROJECT", "Acme project", 0.9)
	rec.EntityDetected("EMAIL_ADDRESS", "Staff mail", 0.9)
	rec.EntityDetected("EMAIL_ADDRESS", "EmailRecognizer", 1)

	hb := c.snapshot(time.Now())
	if hb.EntityCounts[metrics.CustomEntityType] != 2 || hb.EntityCounts["EMAIL_ADDRESS"] != 1 || len(hb.EntityCounts) != 2 {
		t.Fatalf("heartbeat entity_counts = %v, want CUSTOM:2 EMAIL_ADDRESS:1", hb.EntityCounts)
	}
	if len(local.types) != 3 || local.types[0] != "ACME_PROJECT" || local.types[1] != "EMAIL_ADDRESS" {
		t.Fatalf("local recorder saw %v, want the real types", local.types)
	}
}

// TestCollectorKnownEntityTypes: with a known set, any other type name is
// counted as CUSTOM; without one, every name passes (the old behaviour).
func TestCollectorKnownEntityTypes(t *testing.T) {
	c := NewCollector()
	c.RecordEntity("EMPLOYEE_ID")
	if hb := c.snapshot(time.Now()); hb.EntityCounts["EMPLOYEE_ID"] != 1 {
		t.Fatalf("without a known set: %v, want EMPLOYEE_ID:1", hb.EntityCounts)
	}

	c.KnownEntityTypes([]string{"EMAIL_ADDRESS", "PERSON"})
	rec := WrapRecorder(metrics.NewNoop(), c)
	rec.EntityDetected("EMAIL_ADDRESS", "EmailRecognizer", 1)
	rec.EntityDetected("PERSON", "ENAnomalyRecognizer", 0.5)
	rec.EntityDetected("EMPLOYEE_ID", "whatever", 0.9)
	rec.EntityDetected("my-secret-project", "presidio ad hoc", 0.9)
	rec.EntityDetected(metrics.CustomEntityType, "x", 0.9)

	hb := c.snapshot(time.Now())
	want := map[string]uint64{"EMAIL_ADDRESS": 1, "PERSON": 1, metrics.CustomEntityType: 3}
	if len(hb.EntityCounts) != len(want) {
		t.Fatalf("entity_counts = %v, want %v", hb.EntityCounts, want)
	}
	for k, v := range want {
		if hb.EntityCounts[k] != v {
			t.Fatalf("entity_counts = %v, want %v", hb.EntityCounts, want)
		}
	}
}
