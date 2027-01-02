package wiring_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/wiring"
)

// The portal role adds no component for the inventory: the graph of the maps is polled by the
// requests that read it, so ADR 0080's "no background work" holds (ADR 0087).
func TestPortalRoleRunsNoGraphRefresh(t *testing.T) {
	cfg, err := server.LoadConfig(writeFile(t, "c.yaml", `
role: portal
database: {url_file: `+writeFile(t, "url", "postgres://unused")+`}
http:
  addr: "127.0.0.1:0"
  portal_addr: "127.0.0.1:0"
  portal_inventory: {claim: acr, values: [mfa]}
auth:
  oidc: {issuer: "https://id.example.org", audience: [trica], interactive_clients: [trica-web]}
`))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range wiring.New(cfg, "test").Components() {
		names = append(names, c.Name)
		if c.Mount != nil {
			t.Errorf("component %s mounts something on http.addr", c.Name)
		}
	}
	if want := []string{"portal", "theme"}; !slices.Equal(names, want) {
		t.Errorf("components %v, want %v", names, want)
	}
}

// The whole listener, with an identity provider that signs the tokens: what every caller of
// the three kinds gets on the declared paths, and on what is never there. Needs PostgreSQL.
func TestPortalInventoryListener(t *testing.T) {
	issuer, sign := oidcIssuer(t)
	r := newRig(t, `
http:
  addr: "127.0.0.1:0"
  portal_addr: "127.0.0.1:0"
  portal_inventory:
    claim: acr
    values: [mfa]
    max_token_lifetime: 15m
    rate_limit: {per_person: {rate: 0.001, burst: 8}}
auth:
  rate_limit: {rate: 1000, burst: 1000}
  group_roles: {staff: [viewer], clerks: [requester]}
  oidc:
    issuer: "`+issuer.URL+`"
    audience: [trica]
    interactive_clients: [trica-web]
`, func(r *rig) { r.oidcClient = issuer.Client() })
	portal := "http://" + r.portalAddr()

	if code, body := r.do("POST", "/api/v1/batches", r.token, topology()); code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, body)
	}
	var found struct{ Items []struct{ ID string } }
	code, body := r.do("GET", "/api/v1/search?q=srv-01", r.readToken, "")
	if err := json.Unmarshal([]byte(body), &found); err != nil || code != http.StatusOK || len(found.Items) == 0 {
		t.Fatalf("search: %d %s %v", code, body, err)
	}
	id := found.Items[0].ID
	const missing = "9a9a9a9a-0000-4000-8000-000000000000"

	person := func(sub string, over map[string]any) string {
		claims := map[string]any{"sub": sub, "azp": "trica-web", "email": sub + "@example.org", "email_verified": true,
			"groups": []string{"staff"}, "acr": "mfa", "exp": time.Now().Add(10 * time.Minute).Unix()}
		for k, v := range over {
			claims[k] = v
		}
		return sign(claims)
	}
	on := func(method, path, token string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, portal+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(raw)
	}
	paths := func(obj string) []string {
		return []string{"/api/v1/schema", "/api/v1/schema/types/device", "/api/v1/objects", "/api/v1/objects/" + obj,
			"/api/v1/objects/" + obj + "/provenance", "/api/v1/objects/" + obj + "/history", "/api/v1/objects/" + obj + "/series?key=power_w",
			"/api/v1/objects/" + obj + "/series/keys", "/api/v1/objects/" + obj + "/relations", "/api/v1/objects/" + obj + "/placement-history",
			"/api/v1/objects/" + obj + "/faces", "/api/v1/objects/" + obj + "/airflow", "/api/v1/objects/" + obj + "/timeline",
			"/api/v1/relations?type=depends_on", "/api/v1/search?q=srv", "/api/v1/topology/map?level=global", "/api/v1/applications/map",
			"/api/v1/impact?objects=" + obj, "/api/v1/racks/" + obj + "/contents", "/api/v1/racks/" + obj + "/removed",
			"/api/v1/device-types/unknown-model/front"}
	}

	// Nobody who is not a signed-in person reads anything: no token, whatever it can do on the console.
	for name, token := range map[string]string{"an administrator's token": r.adminToken, "a read token": r.readToken, "no credential": ""} {
		for _, p := range paths(id) {
			if code, _, body := on("GET", p, token); code != http.StatusUnauthorized {
				t.Errorf("%s GET %s: %d %s, want 401", name, p, code, body)
			}
		}
	}

	// A person with the role and the proof reads what the portal's API server was given to read:
	// the graph, the library, the images. Whatever the answer, it is not a crash.
	full := person("full", nil)
	for _, p := range paths(id) {
		code, _, body := on("GET", p, full)
		if code >= 500 {
			t.Errorf("GET %s: %d %s", p, code, body)
		}
	}
	for _, p := range []string{"/api/v1/schema", "/api/v1/objects/" + id, "/api/v1/topology/map?level=global", "/api/v1/applications/map", "/api/v1/impact?objects=" + id} {
		if code, _, body := on("GET", p, full); code != http.StatusOK {
			t.Errorf("GET %s: %d %s, want 200", p, code, body)
		}
	}
	if code, _, body := on("GET", "/api/v1/device-types/unknown-model/front", full); code != http.StatusNotFound {
		t.Errorf("an unknown device model: %d %s", code, body)
	}

	// Without the role: one answer whether the object exists or not.
	clerk := person("clerk", map[string]any{"groups": []string{"clerks"}})
	code1, _, body1 := on("GET", "/api/v1/objects/"+id, clerk)
	code2, _, body2 := on("GET", "/api/v1/objects/"+missing, clerk)
	if code1 != http.StatusForbidden || code2 != http.StatusForbidden || body1 != body2 {
		t.Errorf("no role: %d %s / %d %s", code1, body1, code2, body2)
	}
	// With the role and a password only, or a token that lives an hour: a stronger proof.
	for name, token := range map[string]string{
		"password":   person("pwd", map[string]any{"acr": "pwd"}),
		"no acr":     person("noacr", map[string]any{"acr": nil}),
		"long token": person("long", map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
	} {
		code, _, body := on("GET", "/api/v1/objects/"+id, token)
		if code != http.StatusForbidden || !strings.Contains(body, `"code":"strong_authentication_required"`) || !strings.Contains(body, `"acr_values":"mfa"`) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	// The desk answers a password-only session as it always did.
	if code, _, body := on("GET", "/api/v1/me", person("pwd2", map[string]any{"acr": "pwd"})); code != http.StatusOK {
		t.Errorf("/me with a password only: %d %s", code, body)
	}

	// Past the limit: 429.
	limited := person("limited", nil)
	var last int
	for i := 0; i < 10; i++ {
		last, _, _ = on("GET", "/api/v1/search?q=srv", limited)
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("tenth search: %d, want 429", last)
	}

	// Headers fit for a public site, on the API's answers and the page's.
	_, h, _ := on("GET", "/api/v1/schema", full)
	if h.Get("Cache-Control") != "no-store" || h.Get("Vary") != "Authorization" || h.Get("Content-Security-Policy") == "" || h.Get("Strict-Transport-Security") == "" {
		t.Errorf("API answer headers: %v", h)
	}
	_, h, _ = on("GET", "/portal", "")
	if !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") || h.Get("Referrer-Policy") != "no-referrer" || h.Get("Strict-Transport-Security") == "" {
		t.Errorf("page headers: %v", h)
	}

	// Never there, with any credential.
	for _, tc := range [][2]string{{"GET", "/mcp"}, {"POST", "/mcp"}, {"GET", "/metrics"}, {"GET", "/healthz"}, {"GET", "/readyz"},
		{"POST", "/api/v1/batches"}, {"POST", "/api/v1/batches/preview"}, {"GET", "/api/v1/openapi.json"}, {"GET", "/api/v1/collectors"},
		{"GET", "/api/v1/proposals"}, {"POST", "/api/v1/proposals/" + missing + "/approve"}, {"GET", "/api/v1/ui/themes"},
		{"GET", "/api/v1/desk/admin/blocked"}, {"GET", "/api/v1/whohad"}} {
		for _, token := range []string{"", full, r.adminToken} {
			if code, _, body := on(tc[0], tc[1], token); code != http.StatusNotFound {
				t.Errorf("%s %s: %d %s, want 404", tc[0], tc[1], code, body)
			}
		}
	}
}
