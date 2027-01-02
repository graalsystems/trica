package wiring_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
)

// The link from an object to its tickets (ADR 0087): the tickets a person may already see
// whose answers hold the object's id as a whole value; the filter is for who reads the
// inventory. Needs PostgreSQL (the filter is a jsonb path in the query).
func TestDeskTicketsOfAnObject(t *testing.T) {
	issuer, sign := oidcIssuer(t)
	dir := t.TempDir()
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(mustRead(t, "../../docs/examples/desk/"+name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, `
http: {addr: "127.0.0.1:0", portal_addr: "127.0.0.1:0"}
auth:
  oidc:
    issuer: "`+issuer.URL+`"
    audience: [trica]
    interactive_clients: [trica-web]
  group_roles: {staff: [requester], readers: [requester, viewer]}
desk: {definitions_dir: `+dir+`}
`, func(r *rig) { r.oidcClient = issuer.Client() })
	r.metric("trica_desk_definitions_revision 1")
	portal := "http://" + r.portalAddr()

	person := func(name, group string) string {
		return sign(map[string]any{"sub": name, "email": name + "@example.com", "email_verified": true, "groups": []string{group}, "azp": "trica-web"})
	}
	on := func(method, path, token, body string, out any) int {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, portal+"/api/v1"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, raw)
			}
		}
		return res.StatusCode
	}
	const device, other = "0f7f3b52-8d16-4a8a-9c57-0d1b6c8a1e01", "9a9a9a9a-0000-4000-8000-000000000000"
	reader, clerk := person("reader.one", "readers"), person("clerk.one", "staff")
	file := func(token, oldDevice string) api.DeskTicket {
		t.Helper()
		var ticket api.DeskTicket
		body := `{"type":"standard-hardware","answers":{"item":"screen","reason":"change","entity":"fr","old_device":"` + oldDevice + `"}}`
		if code := on("POST", "/desk/tickets", token, body, &ticket); code != 201 {
			t.Fatalf("filed: %d %+v", code, ticket)
		}
		return ticket
	}
	about := file(reader, device)
	file(reader, "a laptop")
	file(clerk, device) // somebody else's: not the reader's to see

	list := func(token, object string) (int, []string) {
		var page api.Page[api.DeskTicketSummary]
		code := on("GET", "/desk/tickets?scope=visible&object="+object, token, "", &page)
		var keys []string
		for _, it := range page.Items {
			keys = append(keys, it.Key)
		}
		return code, keys
	}
	if code, keys := list(reader, device); code != 200 || len(keys) != 1 || keys[0] != about.Key {
		t.Errorf("the tickets of the device: %d %v, want only %s", code, keys, about.Key)
	}
	if code, keys := list(reader, other); code != 200 || len(keys) != 0 {
		t.Errorf("the tickets of another object: %d %v", code, keys)
	}
	var problem api.Problem
	if code := on("GET", "/desk/tickets?object="+device, clerk, "", &problem); code != 403 || problem.Detail != "the inventory is not open to this account" {
		t.Errorf("without read: %d %+v", code, problem)
	}
	// Without the filter, the same person lists as before.
	if code := on("GET", "/desk/tickets", clerk, "", nil); code != 200 {
		t.Errorf("without the filter: %d", code)
	}
}
