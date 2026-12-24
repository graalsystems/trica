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

// The desk as a server wires it, with the real verifier and authorizer: a purchase filed
// on the portal, approved by the person the price designates, and refused to every
// program (ADR 0074).
func TestDeskPurchaseOverHTTP(t *testing.T) {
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
  group_roles: {staff: [requester], owners: [desk-admin]}
desk: {definitions_dir: `+dir+`}
`, func(r *rig) { r.oidcClient = issuer.Client() })
	r.metric("trica_desk_definitions_revision 1")
	portal := "http://" + r.portalAddr()

	person := func(name, client string) string {
		claims := map[string]any{"sub": name, "email": name + "@example.com", "email_verified": true,
			"groups": []string{"staff"}, "azp": client}
		return sign(claims)
	}
	on := func(base, method, path, token, body string, out any) int {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, base+"/api/v1"+path, strings.NewReader(body))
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

	requester, approver := person("some.one", "trica-web"), person("buyer.one", "trica-web")
	var ticket api.DeskTicket
	if code := on(portal, "POST", "/desk/tickets", requester,
		`{"type":"standard-hardware","answers":{"item":"screen","reason":"change","entity":"fr"}}`, &ticket); code != 201 || ticket.FiledVia != "portal" {
		t.Fatalf("filed: %d %+v", code, ticket)
	}
	decision := "/desk/tickets/" + ticket.ID + "/approvals/" + ticket.Approvals[0].ID + "/decision"
	const approve = `{"verdict":"approve"}`
	var problem api.Problem
	refused := func(base, name, token string, status int, slug string) {
		t.Helper()
		problem = api.Problem{}
		if code := on(base, "POST", decision, token, approve, &problem); code != status || problem.Type != "urn:trica:problem:"+slug {
			t.Errorf("%s: %d %+v, want %d %s", name, code, problem, status, slug)
		}
	}
	refused(portal, "the requester", requester, 403, "not-eligible")
	refused(r.base, "the requester on the console", requester, 403, "not-eligible")
	refused(r.base, "another client", person("buyer.one", "batch"), 403, "human-only")
	refused(r.base, "an exchanged token", sign(map[string]any{"sub": "buyer.one", "email": "buyer.one@example.com",
		"email_verified": true, "groups": []string{"staff"}, "azp": "trica-web", "act": map[string]any{"sub": "assistant"}}), 403, "human-only")
	refused(portal, "somebody else", person("nobody.else", "trica-web"), 404, "not-found")
	refused(r.base, "an API token", r.adminToken, 403, "forbidden")
	if code := on(portal, "POST", decision, approver, approve, &ticket); code != 200 || ticket.State != "open" {
		t.Fatalf("approved: %d %+v", code, ticket)
	}
	refused(portal, "a second decision", approver, 409, "already-decided")

	// Administration is on the main listener only, and a reload counts in the metrics.
	owner := sign(map[string]any{"sub": "owner", "email": "owner@example.com", "email_verified": true,
		"groups": []string{"owners"}, "azp": "trica-web"})
	if code := on(portal, "POST", "/desk/admin/definitions/reload", owner, "", nil); code != http.StatusNotFound {
		t.Errorf("reload on the portal: %d, want 404", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "groups.yaml"), []byte("not: definitions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := on(r.base, "POST", "/desk/admin/definitions/reload", owner, "", &problem); code != http.StatusUnprocessableEntity {
		t.Errorf("reload of a broken directory: %d %+v", code, problem)
	}
	r.metric(`trica_desk_definitions_refused_total{reason="invalid"} 1`)
}
