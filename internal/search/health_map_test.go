package search

import (
	"encoding/json"
	"maps"
	"os"
	"testing"
)

// The console maps the same words: the shared file keeps both sides equal.
func TestWorkloadHealthVectors(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/inventory/testdata/workload-health.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(workloadHealth, want) {
		t.Errorf("workloadHealth = %v, the shared file says %v", workloadHealth, want)
	}
}
