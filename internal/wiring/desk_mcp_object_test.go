package wiring_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/pkg/sdk"
)

const deviceType = `
  - key: device-issue
    kind: request
    title: {en: Device issue}
    filing: {by: [everyone], on_behalf: [office-admin]}
    fields:
      - {key: device, kind: object, source: requester_devices, label: {en: Device}}
    watchers: [office-admin]
`

// seedDevices fills the inventory through the reconcile engine: one person with a laptop,
// a colleague with another, and a second person with two laptops.
func seedDevices(t *testing.T, dbURL string) map[string]string {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	reg := schema.Builtin()
	re := &reconcile.Engine{Store: st, Schema: func() *schema.Registry { return reg }, Policy: reconcile.Policy{AbsentAfter: time.Hour}, Now: func() time.Time { return now }}
	b := sdk.NewBatch("intune:test", sdk.ScopeFull)
	b.ObservedAt = now
	b.Object("p1", "person").Identify("email", "some.one@example.com").Set("name", "Some One")
	b.Object("p2", "person").Identify("email", "admin.one@example.com").Set("name", "Admin One")
	for _, d := range [][2]string{{"lap-1", "S1"}, {"lap-2", "S2"}, {"lap-3", "S3"}} {
		b.Object(d[0], "device").Identify("serial", d[1]).Identify("name", d[0]).Set("model", "Laptop 14").Set("os_name", "Windows").Set("os_version", "11")
	}
	b.Relate("used_by", "lap-1", "p1")
	b.Relate("used_by", "lap-2", "p2")
	b.Relate("used_by", "lap-3", "p2")
	if _, err := re.Apply(ctx, b, "", ""); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	rows, err := st.Pool.Query(ctx, `SELECT display, id::text FROM objects`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			t.Fatal(err)
		}
		ids[n] = id
	}
	return ids
}

func deviceIDs(t *testing.T, got map[string]any) []string {
	t.Helper()
	var out []string
	for _, d := range got["devices"].([]any) {
		out = append(out, d.(map[string]any)["name"].(string))
	}
	return out
}

// Criterion 11: an assistant acting for a person gets the devices and the refusals of the
// REST path, and filing refuses an identifier nobody was offered.
func TestDeskMCPDeviceField(t *testing.T) {
	r, _, sign := deskRigWith(t, deviceType)
	ids := seedDevices(t, r.url)
	if ids["lap-1"] == "" {
		t.Fatalf("seed: %v", ids)
	}
	plain := r.deskSession(exchanged(sign, "some.one"))
	office := r.deskSession(exchanged(sign, "admin.one"))

	described, problem := deskCall(t, plain, "desk_describe_request_type", map[string]any{"type": "device-issue"})
	if problem != "" || !strings.Contains(asJSON(described), `"source":"requester_devices"`) {
		t.Fatalf("describe: %v %s", described, problem)
	}

	lookup := func(name string, extra map[string]any) (map[string]any, string) {
		args := map[string]any{"type": "device-issue", "field": "device"}
		for k, v := range extra {
			args[k] = v
		}
		if name == "plain" {
			return deskCall(t, plain, "desk_lookup_options", args)
		}
		return deskCall(t, office, "desk_lookup_options", args)
	}
	mine, problem := lookup("plain", nil)
	if problem != "" || len(deviceIDs(t, mine)) != 1 || deviceIDs(t, mine)[0] != "lap-1" {
		t.Fatalf("own devices: %v %s", mine, problem)
	}
	if same, _ := lookup("plain", map[string]any{"for": "SOME.One@Example.com"}); len(deviceIDs(t, same)) != 1 {
		t.Errorf("own address in capitals: %v", same)
	}
	theirs, problem := lookup("office", map[string]any{"for": "some.one@example.com"})
	if !strings.HasPrefix(problem, "not-allowed") || len(deviceIDs(t, theirs)) != 0 {
		t.Errorf("an assistant never looks up for somebody else: %v %s", theirs, problem)
	}

	// The same refusal, whether or not the person exists, as the REST path gives.
	var refusals []string
	for _, f := range []string{"admin.one@example.com", "ghost@example.org"} {
		_, problem := lookup("plain", map[string]any{"for": f})
		refusals = append(refusals, problem)
	}
	if !strings.HasPrefix(refusals[0], "not-allowed") || refusals[0] != refusals[1] {
		t.Errorf("refusals: %q", refusals)
	}
	token := sign(map[string]any{"sub": "some.one", "email": "some.one@example.com", "email_verified": true, "groups": []string{"staff"}, "azp": "trica-web"})
	status, body := r.do("GET", "/api/v1/desk/types/device-issue/fields/device/options?for="+url.QueryEscape("admin.one@example.com"), token, "")
	if status != http.StatusForbidden || !strings.Contains(body, "not-allowed") {
		t.Errorf("REST: %d %s", status, body)
	}
	status, body = r.do("GET", "/api/v1/desk/types/device-issue/fields/device/options", token, "")
	if status != http.StatusOK || !strings.Contains(body, ids["lap-1"]) || strings.Contains(body, ids["lap-2"]) {
		t.Errorf("REST own devices: %d %s", status, body)
	}

	file := func(answer map[string]any, confirm bool) (map[string]any, string) {
		args := map[string]any{"type": "device-issue", "answers": map[string]any{"device": answer}, "confirm": confirm}
		if confirm {
			args["action_key"], args["work_item_key"] = "run-dev", "WORK-9"
		}
		return deskCall(t, plain, "desk_open_ticket", args)
	}
	var messages []string
	for _, forged := range []string{ids["lap-2"], "0f8fad5b-d9cb-469f-a165-70867728950e", "not-a-uuid", ids["Some One"]} {
		for _, confirm := range []bool{false, true} {
			_, problem := file(map[string]any{"id": forged}, confirm)
			if !strings.HasPrefix(problem, "invalid-form:") {
				t.Errorf("%q confirm=%v: %q", forged, confirm, problem)
			}
			messages = append(messages, problem)
		}
	}
	for _, m := range messages {
		if m != messages[0] {
			t.Errorf("the refusal differs: %q, %q", m, messages[0])
		}
	}
	found, _ := deskCall(t, plain, "desk_search_tickets", nil)
	if found["total"] != float64(0) {
		t.Fatalf("a refused filing wrote a ticket: %v", found)
	}
	filed, problem := file(map[string]any{"id": ids["lap-1"]}, true)
	if problem != "" || filed["created"] != true {
		t.Fatalf("a device offered: %v %s", filed, problem)
	}
	ticket, _ := filed["ticket"].(map[string]any)
	key, _ := ticket["key"].(string)
	seen, problem := deskCall(t, plain, "desk_get_ticket", map[string]any{"ticket": key})
	if problem != "" || !strings.Contains(asJSON(seen), `"serial":"S1"`) {
		t.Fatalf("the ticket keeps the copy: %v %s", seen, problem)
	}
}
