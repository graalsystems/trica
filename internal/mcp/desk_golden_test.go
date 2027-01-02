package mcp_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"slices"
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
	// An assistant groups the types by the category the list gives.
	var list struct {
		Tools []struct {
			Name   string `json:"name"`
			Output struct {
				Properties struct {
					Types struct {
						Items struct {
							Properties map[string]any `json:"properties"`
							Required   []string       `json:"required"`
						} `json:"items"`
					} `json:"types"`
				} `json:"properties"`
			} `json:"outputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(got, &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name != "desk_list_request_types" {
			continue
		}
		found = true
		item := tool.Output.Properties.Types.Items
		if _, ok := item.Properties["category"]; !ok {
			t.Errorf("desk_list_request_types does not return the category of a type: %v", item.Properties)
		}
		if slices.Contains(item.Required, "category") {
			t.Error("category is required: a type without one omits it")
		}
	}
	if !found {
		t.Error("desk_list_request_types is not defined")
	}
}

// No tool of the desk takes a file, bytes or a name of an upload, and none is about attachments:
// a person uploads in the portal, and what an assistant may know of a file is its name.
func TestNoDeskToolTakesAFile(t *testing.T) {
	raw, err := mcp.DeskToolDefinitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Tools []struct {
			Name  string         `json:"name"`
			Input map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var walk func(tool string, v any)
	walk = func(tool string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				low := strings.ToLower(k)
				for _, bad := range []string{"file", "bytes", "upload", "attachment", "content", "base64", "blob"} {
					if strings.Contains(low, bad) {
						t.Errorf("%s: an input called %q", tool, k)
					}
				}
				if k == "contentEncoding" || k == "contentMediaType" || (k == "format" && (child == "binary" || child == "byte")) {
					t.Errorf("%s: an input of binary content", tool)
				}
				walk(tool, child)
			}
		case []any:
			for _, child := range x {
				walk(tool, child)
			}
		}
	}
	for _, tool := range doc.Tools {
		for _, bad := range []string{"upload", "attach", "download", "file"} {
			if strings.Contains(tool.Name, bad) {
				t.Errorf("tool %q is about files", tool.Name)
			}
		}
		walk(tool.Name, tool.Input)
	}
}
