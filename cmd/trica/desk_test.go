package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// copyDesk copies the example definitions, without their lock, to a directory of its own.
func copyDesk(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob("../../docs/examples/desk/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no example: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func rewrite(t *testing.T, file, old, new string) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		t.Fatalf("%q is not in %s", old, file)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(raw), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDeskCommands(t *testing.T) {
	const examples = "../../docs/examples/desk"
	out, err := runCmd(t, "desk", "check", examples)
	if err != nil || !strings.Contains(out, "types: 4") {
		t.Fatalf("check: %q %v", out, err)
	}
	if out, err = runCmd(t, "desk", "lock", "--check", examples); err != nil {
		t.Fatalf("the example lock: %q %v", out, err)
	}

	out, err = runCmd(t, "desk", "plan", examples, "--type", "standard-hardware", "--requester", "buyer.one@example.com",
		"--answer", "item=laptop-a", "--answer", "reason=change", "--answer", "entity=fr")
	for _, want := range []string{"amount: 1400.00 EUR", "stage 1, purchasing: buyer.two@example.com", "provider-order: office-admin, sent to it-provider (on_click)"} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("plan: %q %v, want %q", out, err, want)
		}
	}
	out, err = runCmd(t, "desk", "plan", "--type", "standard-hardware", "--requester", "buyer.one@example.com", "--filer", "admin.one@example.com",
		"--answer", "item=screen", "--answer", "reason=change", "--answer", "entity=fr", examples)
	if err != nil || !strings.Contains(out, "purchasing-under-500: fallback purchasing: buyer.two@example.com") {
		t.Fatalf("plan with a fallback: %q %v", out, err)
	}
	out, err = runCmd(t, "desk", "plan", examples, "--type", "equipment-incident", "--requester", "a@example.com",
		"--answer", "equipment=screen", "--answer", "symptom=dark")
	if err != nil || !strings.Contains(out, "approvals: none") || !strings.Contains(out, "handled by: licence-admins") {
		t.Fatalf("plan of an incident: %q %v", out, err)
	}

	for _, args := range [][]string{
		{"desk"}, {"desk", "paths"}, {"desk", "paths", "--json", "more"}, {"desk", "check"}, {"desk", "check", examples, "more"},
		{"desk", "plan", examples}, {"desk", "plan", examples, "--answer", "noequals"},
		{"desk", "plan", examples, "--type", "x", "--requester", "a@example.com", "--answer", "a=1", "--answer", "a=2"},
		{"desk", "plan", examples, "--type", "x", "--requester", "a@example.com"},
		{"desk", "check", filepath.Join(examples, "absent")},
	} {
		if out, err := runCmd(t, args...); err == nil {
			t.Errorf("%v accepted: %q", args, out)
		}
	}
}

func TestDeskCheckPrintsRefusals(t *testing.T) {
	dir := copyDesk(t)
	rewrite(t, filepath.Join(dir, "types.yaml"), "group: technical-direction,", "group: nobody,")
	for _, cmd := range []string{"check", "lock"} {
		out, err := runCmd(t, "desk", cmd, dir)
		if err == nil || !strings.Contains(out, `refused: type software-licence, approval 3: unknown group "nobody"`) {
			t.Fatalf("%s: %q %v", cmd, out, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "desk.lock")); err == nil {
		t.Error("refused definitions were locked")
	}
}

func TestDeskLock(t *testing.T) {
	dir := copyDesk(t)
	types, groups := filepath.Join(dir, "types.yaml"), filepath.Join(dir, "groups.yaml")
	if _, err := runCmd(t, "desk", "lock", "--check", dir); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("no lock yet: %v", err)
	}
	if out, err := runCmd(t, "desk", "lock", dir); err != nil || !strings.Contains(out, "revision 1") {
		t.Fatalf("first lock: %q %v", out, err)
	}
	if _, err := runCmd(t, "desk", "lock", "--check", dir); err != nil {
		t.Fatal(err)
	}

	rewrite(t, types, "en: Software licence", "en: Licence")
	for _, args := range [][]string{{"desk", "lock", "--check", dir}, {"desk", "lock", dir}} {
		if _, err := runCmd(t, args...); err == nil || !strings.Contains(err.Error(), "types/software-licence") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	rewrite(t, groups, "revision: 1", "revision: 2")
	if _, err := runCmd(t, "desk", "lock", "--check", dir); err == nil || !strings.Contains(err.Error(), "run trica desk lock") {
		t.Fatalf("a stale lock: %v", err)
	}
	if _, err := runCmd(t, "desk", "lock", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := runCmd(t, "desk", "lock", "--check", dir); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "desk.lock"), []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runCmd(t, "desk", "lock", dir); err == nil {
		t.Error("a broken lock was overwritten")
	}
}

// The list a deployment routes to the portal listener, as its tests read it (ADR 0079).
func TestDeskPathsPrintsThePortalContract(t *testing.T) {
	out, err := runCmd(t, "desk", "paths", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string][]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	want := map[string][]string{
		"exact": {"/", "/portal", "/oidc/callback", "/ui-config.json", "/favicon.svg", "/api/v1/me",
			"/api/v1/schema", "/api/v1/objects", "/api/v1/relations", "/api/v1/search", "/api/v1/topology/map",
			"/api/v1/applications/map", "/api/v1/impact"},
		"prefix": {"/portal/", "/assets/", "/theme/", "/api/v1/desk/"},
		"template": {"/api/v1/schema/types/{type}", "/api/v1/objects/{id}", "/api/v1/objects/{id}/provenance",
			"/api/v1/objects/{id}/history", "/api/v1/objects/{id}/series", "/api/v1/objects/{id}/series/keys",
			"/api/v1/objects/{id}/relations", "/api/v1/objects/{id}/placement-history", "/api/v1/objects/{id}/faces",
			"/api/v1/objects/{id}/airflow", "/api/v1/objects/{id}/timeline", "/api/v1/racks/{id}/contents",
			"/api/v1/racks/{id}/removed", "/api/v1/device-types/{slug}/{face}"},
		"deny_prefix": {"/api/v1/desk/admin/"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A category or an icon the definitions do not declare is refused, with the key at fault.
func TestDeskCheckRefusesABadCategoryOrIcon(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"category": {"  - key: standard-hardware\n    kind: request\n", "  - key: standard-hardware\n    kind: request\n    category: nope\n", `types[].category: "nope"`},
		"icon":     {"types:\n", "categories:\n  - {key: hw, title: {en: Hardware}, icon: nope}\ntypes:\n", `categories[].icon: "nope"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDesk(t)
			rewrite(t, filepath.Join(dir, "types.yaml"), c.old, c.new)
			out, err := runCmd(t, "desk", "check", dir)
			if err == nil || !strings.Contains(out+err.Error(), c.want) {
				t.Fatalf("check: %q %v, want an error with %q", out, err, c.want)
			}
		})
	}
}

// The new keys pass the check once they are declared.
func TestDeskCheckAcceptsCategories(t *testing.T) {
	dir := copyDesk(t)
	rewrite(t, filepath.Join(dir, "types.yaml"), "types:\n", "categories:\n  - {key: hw, title: {en: Hardware}, icon: laptop}\ntypes:\n")
	rewrite(t, filepath.Join(dir, "types.yaml"), "  - key: standard-hardware\n    kind: request\n", "  - key: standard-hardware\n    kind: request\n    category: hw\n    keywords: {fr: [ordinateur]}\n")
	if out, err := runCmd(t, "desk", "check", dir); err != nil {
		t.Fatalf("check: %q %v", out, err)
	}
}
