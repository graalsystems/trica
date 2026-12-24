package mcp_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/mcp"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files")

const deskGolden = "testdata/desk_tools.golden.json"

// The definitions of the desk tools are a contract: a client approves each and closes a
// tool whose definition changes. A change here goes into the release notes.
func TestDeskToolDefinitionsAreCurrent(t *testing.T) {
	got, err := mcp.DeskToolDefinitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if *updateGolden {
		if err := os.WriteFile(deskGolden, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(deskGolden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("%s is not current: run go test ./internal/mcp -run DeskToolDefinitions -update, and say so in the release notes", deskGolden)
	}
	var doc struct {
		Tools []struct {
			Name        string         `json:"name"`
			Annotations map[string]any `json:"annotations"`
			Output      map[string]any `json:"outputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for _, tool := range doc.Tools {
		if !strings.HasPrefix(tool.Name, "desk_") || tool.Output == nil {
			t.Errorf("%s: want a desk_ name and an output schema", tool.Name)
		}
		if write := tool.Name == "desk_open_ticket" || tool.Name == "desk_add_comment"; tool.Annotations["readOnlyHint"] == write {
			t.Errorf("%s: readOnlyHint %v", tool.Name, tool.Annotations["readOnlyHint"])
		}
		for _, bad := range []string{"approve", "reject", "decide", "cancel", "close", "send", "erase", "delete"} {
			if strings.Contains(tool.Name, bad) {
				t.Errorf("tool %q: nothing on the desk's endpoint does that", tool.Name)
			}
		}
	}
}
