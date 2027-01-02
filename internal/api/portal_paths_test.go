package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
)

func TestPortalPathsAllows(t *testing.T) {
	list := PortalPaths()
	for _, p := range []string{
		"/", "/portal", "/portal/", "/portal/tickets/4", "/oidc/callback", "/ui-config.json", "/favicon.svg",
		"/assets/index-3f2a.js", "/theme/theme.css", "/api/v1/me", "/api/v1/desk/tickets", "/api/v1/desk/tickets/",
		"/api/v1/objects", "/api/v1/objects/4", "/api/v1/objects/4/timeline", "/api/v1/search", "/api/v1/schema/types/device",
		"/api/v1/device-types/x/front",
	} {
		if !list.Allows(p) {
			t.Errorf("%q is refused", p)
		}
	}
	for _, p := range []string{
		"", "*", "portal", "//", "//portal", "/portal//x", "/portalx", "/objects", "/index.html",
		"/healthz", "/readyz", "/metrics", "/mcp", "/mcp/", "/api", "/api/v1", "/api/v1/", "/api/v1/me/",
		"/api/v1/objects/", "/api/v1/objects//history", "/api/v1/objects/x/y", "/api/v1/objects/x/device-type-candidates", "/api/v1/whohad", "/api/v1/openapi.json", "/api/v1/desk", "/api/v1/deskx",
		"/api/v1/desk/admin", "/api/v1/desk/admin/", "/api/v1/desk/admin/blocked",
		"/assets/../metrics", "/assets/..", "/portal/../api/v1/objects", "/theme/./x", "/api/v1/desk/x/../admin/y",
		"/oidc/callback/", "/ui-config.json/",
	} {
		if list.Allows(p) {
			t.Errorf("%q is allowed", p)
		}
	}
}

// The marks on the route table and the declared list say the same thing: GET /me and
// everything under /desk/ but /desk/admin/ is served on the portal, and nothing else. A
// route added under /desk/ without the mark, or marked outside it, fails here.
func TestPortalRoutesMatchTheDeclaredPaths(t *testing.T) {
	s := &Server{}
	list := PortalPaths()
	marked := 0
	for _, rt := range s.routeTable() {
		want := list.Allows(Prefix + rt.Path)
		if rt.Portal != want {
			t.Errorf("%s %s: Portal is %v, the declared list says %v", rt.Method, rt.Path, rt.Portal, want)
		}
		if !rt.Portal {
			continue
		}
		marked++
		if rt.Action == "" {
			t.Errorf("%s %s: a portal route needs an authenticated caller", rt.Method, rt.Path)
		}
	}
	if marked == 0 {
		t.Fatal("no route is marked Portal")
	}
}

// The portal listener serves the marked routes and answers 404 to the rest, never 405.
// Stand-ins are added to the table, beside the routes of the desk.
func TestPortalGate(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	person := Grant{Principal: Principal{Subject: "abc", Kind: KindUser}, Actions: []string{ActionDeskUse, ActionRead}}
	srv, err := New(Config{Engine: &reconcile.Engine{Store: &store.Store{}, Schema: schema.Builtin},
		Authorizer: &StaticAuthorizer{Tokens: map[string]Grant{"jwt": person}}, Auditor: &MemoryAuditor{}, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	answer := func(c *call) error { return c.json(http.StatusOK, "stand-in") }
	srv.routes = append(srv.routes,
		route{Method: "GET", Path: "/desk/stand-in/{id}", ID: "standIn", Action: ActionDeskUse, Portal: true, H: answer},
		route{Method: "GET", Path: "/desk/unmarked", ID: "standInUnmarked", Action: ActionDeskUse, H: answer},
		// Marked by mistake: the gate still refuses the administration.
		route{Method: "GET", Path: "/desk/admin/stand-in", ID: "standInAdmin", Action: ActionDeskUse, Portal: true, H: answer})
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ui") })
	gate := PortalGate(srv.PortalHandler(), ui)

	do := func(h http.Handler, method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://portal.example.com/", nil)
		r.URL.Path = path
		r.Header.Set("Authorization", "Bearer jwt")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, p := range []string{"/api/v1/me", "/api/v1/desk/stand-in/4"} {
		if w := do(gate, "GET", p); w.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", p, w.Code, w.Body)
		}
	}
	if w := do(gate, "GET", "/portal/tickets"); w.Code != http.StatusOK || w.Body.String() != "ui" {
		t.Errorf("GET /portal/tickets: %d %s", w.Code, w.Body)
	}
	refused := []string{"/api/v1/desk/unmarked", "/api/v1/desk/admin/stand-in", "/api/v1/desk/nothing"}
	for _, rt := range srv.routes {
		if !rt.Portal {
			refused = append(refused, Prefix+strings.NewReplacer("{", "", "}", "").Replace(rt.Path))
		}
	}
	methods := []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"}
	for _, m := range methods {
		for _, p := range append(slices.Clone(refused), "/metrics", "/healthz", "/mcp", "/objects") {
			if w := do(gate, m, p); w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d, want 404", m, p, w.Code)
			}
		}
		if m == "GET" || m == "HEAD" {
			continue
		}
		// A portal path with another method is not there either: no 405.
		for _, p := range []string{"/api/v1/me", "/api/v1/desk/stand-in/4", "/", "/portal", "/assets/x.js", "/ui-config.json"} {
			w := do(gate, m, p)
			if w.Code != http.StatusNotFound || w.Header().Get("Allow") != "" {
				t.Errorf("%s %s: %d (Allow %q), want 404", m, p, w.Code, w.Header().Get("Allow"))
			}
		}
	}
	// PortalHandler holds on its own, without the gate in front.
	for _, p := range []string{"/api/v1/desk/unmarked", "/api/v1/objects"} {
		if w := do(srv.PortalHandler(), "GET", p); w.Code != http.StatusNotFound {
			t.Errorf("PortalHandler GET %s: %d", p, w.Code)
		}
	}
	// Without a web UI, the web paths are not there.
	if w := do(PortalGate(srv.PortalHandler(), nil), "GET", "/portal"); w.Code != http.StatusNotFound {
		t.Errorf("no web UI: GET /portal: %d", w.Code)
	}
}
