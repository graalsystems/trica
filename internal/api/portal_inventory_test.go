package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
)

// The D1 list of ADR 0087, as a literal: adding a route to publicInventory without changing
// this list fails TestPublicInventoryIsTheDeclaredList.
var declaredInventory = []string{
	"getSchema", "getSchemaType", "listObjects", "getObject", "getObjectProvenance", "getObjectHistory",
	"getObjectSeries", "getObjectSeriesKeys", "getObjectRelations", "getPlacementHistory", "getObjectFaces",
	"getObjectAirflow", "getObjectTimeline", "listRelations", "search", "getTopologyMap", "getApplicationMap",
	"getImpact", "getRackContents", "getRackRemoved", "getDeviceTypeImage",
}

// Never on the public listener, whatever is added to the table: a route with one of these ids
// fails the test if it is marked Portal. The list is a literal on purpose.
var neverPublic = []string{
	"getHealthz", "getReadyz", "getOpenAPI", "getCollectionHealth", "listCollectors", "getCollector",
	"listCollectorInstances", "getCollectorInstance", "getLiveTopology", "getDeviceTypeCandidates", "whoHad",
	"listChanges", "submitBatch", "previewBatch", "listProposals", "getProposal", "approveProposal",
	"rejectProposal", "listDiscrepancies", "acceptDiscrepancy", "listSavedQueries", "createSavedQuery",
	"getSavedQuery", "deleteSavedQuery", "getThemes", "uploadTheme", "activateTheme", "resetTheme", "deleteTheme",
}

func TestPublicInventoryIsTheDeclaredList(t *testing.T) {
	s := &Server{}
	var marked []string
	for _, rt := range s.routeTable() {
		if rt.Inventory {
			marked = append(marked, rt.ID)
			if !rt.Portal || rt.Method != "GET" || rt.Action != ActionRead || rt.Mutating || rt.Body != nil {
				t.Errorf("%s: an inventory route is a read-only GET that needs read and is Portal", rt.ID)
			}
		}
		if slices.Contains(neverPublic, rt.ID) && rt.Portal {
			t.Errorf("%s is on the portal listener: it never is", rt.ID)
		}
	}
	slices.Sort(marked)
	want := slices.Sorted(slices.Values(declaredInventory))
	if !slices.Equal(marked, want) {
		t.Errorf("marked inventory routes %v, declared %v", marked, want)
	}
	for id := range publicInventory {
		if !slices.Contains(declaredInventory, id) {
			t.Errorf("publicInventory holds %s, which is not in the declared list of the test", id)
		}
	}
	for _, id := range declaredInventory {
		if _, ok := publicInventory[id]; !ok {
			t.Errorf("%s is declared and not in publicInventory", id)
		}
	}
}

// inventoryFixture is a portal listener whose inventory handlers are stand-ins: what is under
// test is the gate in front of them.
type inventoryFixture struct {
	srv   *Server
	gate  http.Handler
	audit *MemoryAuditor
	now   time.Time
	calls int
}

var t1 = time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)

// proof returns a strong proof of a token issued ago minutes ago, living life.
func proof(clock time.Time, acr string, issuedAgo, life time.Duration) Proof {
	return Proof{ACR: acr, IssuedAt: clock.Add(-issuedAgo), ExpiresAt: clock.Add(-issuedAgo + life), AuthTime: clock.Add(-issuedAgo)}
}

func newInventoryFixture(t *testing.T, inv *PortalInventory, people map[string]Grant) *inventoryFixture {
	t.Helper()
	f := &inventoryFixture{audit: &MemoryAuditor{}, now: t1}
	toks := map[string]Grant{}
	for tok, g := range people {
		toks[tok] = g
	}
	srv, err := New(Config{Engine: &reconcile.Engine{Store: &store.Store{}, Schema: schema.Builtin},
		Authorizer: strictAuthorizer{&StaticAuthorizer{Tokens: toks}}, Auditor: f.audit, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return f.now }, PortalInventory: inv})
	if err != nil {
		t.Fatal(err)
	}
	for i := range srv.routes {
		if srv.routes[i].Inventory {
			srv.routes[i].H = func(c *call) error {
				f.calls++
				c.count = 3
				return c.json(http.StatusOK, map[string]any{"limit": c.r.URL.Query().Get("limit"), "items": []string{}})
			}
		}
	}
	f.srv = srv
	f.gate = PortalGate(srv.PortalHandler(), nil)
	return f
}

func (f *inventoryFixture) do(method, path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://portal.example.com/", nil)
	r.URL.Path, r.RemoteAddr = path, "192.0.2.10:4000"
	if i := strings.Index(path, "?"); i >= 0 {
		r.URL.Path, r.URL.RawQuery = path[:i], path[i+1:]
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.gate.ServeHTTP(w, r)
	return w
}

const (
	anID      = "0f7f3b52-8d16-4a8a-9c57-0d1b6c8a1e01"
	missingID = "9a9a9a9a-0000-4000-8000-000000000000"
)

// publicPaths are the concrete paths of the declared routes.
func (f *inventoryFixture) publicPaths(id string) []string {
	var out []string
	for _, rt := range f.srv.routes {
		if rt.Inventory {
			out = append(out, Prefix+strings.NewReplacer("{id}", id, "{type}", "device", "{slug}", "some-model", "{face}", "front").Replace(rt.Path))
		}
	}
	return out
}

// strictAuthorizer answers the global question as the policy of internal/auth does: a grant
// limited to some types or sites does not hold the action "at all" (auth.within).
type strictAuthorizer struct{ *StaticAuthorizer }

func (a strictAuthorizer) Allow(p Principal, action, objType, site string) bool {
	if action == ActionRead && objType == "" && site == "" {
		for _, g := range a.Tokens {
			if g.Principal.Subject == p.Subject && (len(g.Types) > 0 || len(g.Sites) > 0) {
				return false
			}
		}
	}
	return a.StaticAuthorizer.Allow(p, action, objType, site)
}

func person(subject string, actions ...string) Grant {
	return Grant{Principal: Principal{Subject: subject, Kind: KindUser, Interactive: true}, Actions: actions}
}

func withProof(g Grant, p Proof) Grant { g.Principal.Proof = p; return g }

var mfa = &PortalInventory{Claim: "acr", Values: []string{"mfa", "hwk"}, MaxTokenLifetime: 15 * time.Minute, MaxPage: 100,
	PerPerson: LimitBucket{Rate: 1, Burst: 30}, PerAddress: LimitBucket{Rate: 3, Burst: 60}}

func strong(subject string, actions ...string) Grant {
	return withProof(person(subject, actions...), proof(t1, "mfa", time.Minute, 10*time.Minute))
}

func problemOf(t *testing.T, w *httptest.ResponseRecorder) Problem {
	t.Helper()
	var p Problem
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("not a problem: %v: %s", err, w.Body)
	}
	return p
}

func TestInventoryFullCallerReadsEveryDeclaredPath(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"full": strong("ann", ActionRead)})
	paths := f.publicPaths(anID)
	if len(paths) != len(declaredInventory) {
		t.Fatalf("%d paths for %d routes", len(paths), len(declaredInventory))
	}
	for _, p := range paths {
		if w := f.do("GET", p, "full"); w.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", p, w.Code, w.Body)
		}
	}
}

// An API token, an administrator's included, is refused on every path: it is not a person.
func TestInventoryRefusesTokensAndNonInteractiveCallers(t *testing.T) {
	admin := Grant{Principal: Principal{Subject: "admin-token", Kind: KindToken, Source: "api:x", Proof: proof(t1, "mfa", time.Minute, time.Minute)},
		Actions: []string{ActionRead, ActionAdmin, ActionPropose, ActionApprove}}
	program := withProof(person("prog", ActionRead), proof(t1, "mfa", time.Minute, time.Minute))
	program.Principal.Interactive = false
	f := newInventoryFixture(t, mfa, map[string]Grant{"admin": admin, "prog": program})
	for _, tok := range []string{"admin", "prog", "", "unknown"} {
		for _, p := range f.publicPaths(anID) {
			if w := f.do("GET", p, tok); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "items") {
				t.Errorf("token %q GET %s: %d %s", tok, p, w.Code, w.Body)
			}
		}
	}
	if f.calls != 0 {
		t.Errorf("%d handler calls", f.calls)
	}
}

// Without the role, or with a read limited to some types or sites, the answer is one: the
// same status and body for an id that exists, one that does not, and every path of a kind.
func TestInventoryWithoutTheRoleRevealsNothing(t *testing.T) {
	restricted := strong("rita", ActionRead)
	restricted.Types = []string{"rack"}
	bySite := strong("sam", ActionRead)
	bySite.Sites = []string{"site-1"}
	f := newInventoryFixture(t, mfa, map[string]Grant{
		"norole": strong("nora", ActionDeskUse), "types": restricted, "sites": bySite,
	})
	var first string
	for _, tok := range []string{"norole", "types", "sites"} {
		for _, id := range []string{anID, missingID, "not-a-uuid"} {
			for _, p := range f.publicPaths(id) {
				w := f.do("GET", p, tok)
				if w.Code != http.StatusForbidden {
					t.Fatalf("%s GET %s: %d", tok, p, w.Code)
				}
				if first == "" {
					first = w.Body.String()
				}
				if w.Body.String() != first {
					t.Fatalf("%s GET %s: body differs\n%s\n%s", tok, p, w.Body, first)
				}
			}
		}
	}
	if f.calls != 0 {
		t.Errorf("%d handler calls", f.calls)
	}
	if p := problemOf(t, f.do("GET", "/api/v1/objects/"+anID, "norole")); p.Instance != "" || p.Code != "" {
		t.Errorf("refusal carries %+v", p)
	}
}

func TestInventoryStrongAuthentication(t *testing.T) {
	amr := &PortalInventory{Claim: "amr", Values: []string{"otp"}, MaxAge: 5 * time.Minute, MaxTokenLifetime: time.Hour, MaxPage: 100,
		PerPerson: LimitBucket{Rate: 1, Burst: 30}, PerAddress: LimitBucket{Rate: 3, Burst: 60}}
	life := func(p Proof, issuedAgo, life time.Duration) Proof {
		p.IssuedAt, p.ExpiresAt = t1.Add(-issuedAgo), t1.Add(-issuedAgo+life)
		return p
	}
	for name, tc := range map[string]struct {
		cfg   *PortalInventory
		proof Proof
		want  int
	}{
		"acr absent":           {mfa, life(Proof{}, time.Minute, 10*time.Minute), 403},
		"acr password":         {mfa, life(Proof{ACR: "pwd"}, time.Minute, 10*time.Minute), 403},
		"acr mfa":              {mfa, life(Proof{ACR: "mfa"}, time.Minute, 10*time.Minute), 200},
		"acr second value":     {mfa, life(Proof{ACR: "hwk"}, time.Minute, 10*time.Minute), 200},
		"token of one hour":    {mfa, life(Proof{ACR: "mfa"}, time.Minute, time.Hour), 403},
		"no iat":               {mfa, Proof{ACR: "mfa", ExpiresAt: t1.Add(time.Minute)}, 403},
		"no exp":               {mfa, Proof{ACR: "mfa", IssuedAt: t1}, 403},
		"token of ten minutes": {mfa, life(Proof{ACR: "mfa"}, 0, 10*time.Minute), 200},
		"amr with otp":         {amr, Proof{AMR: []string{"pwd", "otp"}, AuthTime: t1.Add(-time.Minute), IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 200},
		"amr password":         {amr, Proof{AMR: []string{"pwd"}, AuthTime: t1.Add(-time.Minute), IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 403},
		"amr none":             {amr, Proof{AuthTime: t1.Add(-time.Minute), IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 403},
		"no auth_time":         {amr, Proof{AMR: []string{"otp"}, IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 403},
		"old sign-in":          {amr, Proof{AMR: []string{"otp"}, AuthTime: t1.Add(-time.Hour), IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 403},
		"auth_time ahead":      {amr, Proof{AMR: []string{"otp"}, AuthTime: t1.Add(time.Hour), IssuedAt: t1.Add(-time.Minute), ExpiresAt: t1.Add(time.Minute)}, 403},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInventoryFixture(t, tc.cfg, map[string]Grant{"p": withProof(person("pat", ActionRead, ActionDeskUse), tc.proof)})
			for _, path := range f.publicPaths(anID) {
				w := f.do("GET", path, "p")
				if w.Code != tc.want {
					t.Fatalf("GET %s: %d %s, want %d", path, w.Code, w.Body, tc.want)
				}
				if tc.want == 403 {
					p := problemOf(t, w)
					if p.Code != CodeStrongAuthentication || p.ACRValues != strings.Join(tc.cfg.Values, " ") || p.MaxAge != int(tc.cfg.MaxAge.Seconds()) {
						t.Fatalf("problem %+v", p)
					}
				}
			}
			if tc.want == 403 && f.calls != 0 {
				t.Errorf("%d handler calls", f.calls)
			}
		})
	}
}

// The gate is about the inventory: a password-only session still uses the desk.
func TestInventoryGateLeavesTheDeskAlone(t *testing.T) {
	weak := withProof(person("wes", ActionRead, ActionDeskUse), Proof{ACR: "pwd"})
	f := newInventoryFixture(t, mfa, map[string]Grant{"weak": weak})
	f.srv.routes = append(f.srv.routes, route{Method: "GET", Path: "/desk/stand-in", ID: "standIn", Action: ActionDeskUse, Portal: true,
		H: func(c *call) error { return c.json(http.StatusOK, "desk") }})
	f.gate = PortalGate(f.srv.PortalHandler(), nil)
	if w := f.do("GET", "/api/v1/desk/stand-in", "weak"); w.Code != http.StatusOK {
		t.Errorf("desk: %d", w.Code)
	}
	if w := f.do("GET", "/api/v1/objects/"+anID, "weak"); w.Code != http.StatusForbidden {
		t.Errorf("inventory: %d", w.Code)
	}
}

// A role withdrawn at the identity provider is a new token without it: refused at once.
func TestInventoryRoleWithdrawn(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"before": strong("val", ActionRead), "after": strong("val2", ActionDeskUse)})
	if w := f.do("GET", "/api/v1/search?q=x", "before"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := f.do("GET", "/api/v1/search?q=x", "after"); w.Code != 403 {
		t.Fatal(w.Code)
	}
}

// With no http.portal_inventory the declared paths are still on the list, and answer 404.
func TestInventorySwitchedOff(t *testing.T) {
	f := newInventoryFixture(t, nil, map[string]Grant{"full": strong("ann", ActionRead)})
	list := PortalPaths()
	for _, p := range f.publicPaths(anID) {
		if !list.Allows(p) {
			t.Errorf("%s is not on the declared list", p)
		}
		for _, tok := range []string{"", "full"} {
			if w := f.do("GET", p, tok); w.Code != http.StatusNotFound {
				t.Errorf("GET %s (%q): %d, want 404", p, tok, w.Code)
			}
		}
	}
}

// Whatever is not marked is a 404 for every method, with no credential and with an
// administrator's session, beside the machine surfaces that are not routes at all.
func TestInventoryNeverServed(t *testing.T) {
	admin := strong("root", ActionRead, ActionPropose, ActionApprove, ActionAdmin, ActionDeskUse, ActionDeskAdmin)
	f := newInventoryFixture(t, mfa, map[string]Grant{"admin": admin})
	paths := []string{"/mcp", "/mcp/", "/metrics", "/healthz", "/readyz", "/api/v1/healthz", "/api/v1/readyz", "/api/v1/openapi.json",
		"/api/v1/batches", "/api/v1/batches/preview", "/api/v1/collectors", "/api/v1/collectors/arista/instances",
		"/api/v1/tokens", "/api/v1/admin/tokens", "/api/v1/desk/admin/blocked", "/api/v1/proposals", "/api/v1/discrepancies",
		"/api/v1/ui/themes", "/api/v1/saved-queries", "/api/v1/whohad", "/api/v1/changes", "/api/v1/topology/live",
		"/api/v1/health/collection", "/api/v1/objects/" + anID + "/device-type-candidates"}
	for _, rt := range f.srv.routes {
		if !rt.Portal {
			paths = append(paths, Prefix+strings.NewReplacer("{id}", anID, "{name}", "x", "{kind}", "x", "{sha256}", "x").Replace(rt.Path))
		}
	}
	for _, m := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"} {
		for _, p := range paths {
			for _, tok := range []string{"", "admin"} {
				if w := f.do(m, p, tok); w.Code != http.StatusNotFound || w.Header().Get("Allow") != "" {
					t.Errorf("%s %s (%q): %d", m, p, tok, w.Code)
				}
			}
		}
	}
	// A listed path with another method is not there either.
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		for _, p := range f.publicPaths(anID) {
			if w := f.do(m, p, "admin"); w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d", m, p, w.Code)
			}
		}
	}
	if f.calls != 0 {
		t.Errorf("%d handler calls", f.calls)
	}
}

func TestInventoryEdgePaths(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"full": strong("ann", ActionRead)})
	for _, p := range []string{"//api/v1/objects", "/api/v1/objects/../metrics", "/api/v1/objects/" + anID + "/", "/api/v1/objects/",
		"/api/v1/search/", "/api/v1/./objects", "/api/v1/objects/" + anID + "/../../whohad", "/api/v1/objects//history"} {
		if w := f.do("GET", p, "full"); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}
	if w := f.do("HEAD", "/api/v1/objects/"+anID, "full"); w.Code != 200 {
		t.Errorf("HEAD: %d", w.Code)
	}
	if w := f.do("HEAD", "/api/v1/objects/"+anID, ""); w.Code != 401 {
		t.Errorf("HEAD without credential: %d", w.Code)
	}
}

func TestInventoryLimits(t *testing.T) {
	cfg := *mfa
	cfg.PerPerson, cfg.PerAddress = LimitBucket{Rate: 1, Burst: 2}, LimitBucket{Rate: 1, Burst: 3}
	f := newInventoryFixture(t, &cfg, map[string]Grant{"a": strong("ann", ActionRead), "b": strong("bob", ActionRead),
		"none": strong("nora", ActionDeskUse), "weak": withProof(person("wes", ActionRead), Proof{ACR: "pwd"})})

	// One person: the third search is 429, with Retry-After and a code; the handler is not reached.
	for i := 0; i < 2; i++ {
		if w := f.do("GET", "/api/v1/search?q=x", "a"); w.Code != 200 {
			t.Fatalf("search %d: %d", i, w.Code)
		}
	}
	calls := f.calls
	w := f.do("GET", "/api/v1/search?q=x", "a")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || problemOf(t, w).Code != "rate_limited" {
		t.Fatalf("third search: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if f.calls != calls {
		t.Error("the limiter's refusal reached the handler")
	}
	// The same bucket serves the list of objects and the relations; a read by id is outside.
	if w := f.do("GET", "/api/v1/objects", "a"); w.Code != 429 {
		t.Errorf("list: %d", w.Code)
	}
	if w := f.do("GET", "/api/v1/relations?type=x", "a"); w.Code != 429 {
		t.Errorf("relations: %d", w.Code)
	}
	if w := f.do("GET", "/api/v1/impact?objects="+anID, "a"); w.Code != 429 {
		t.Errorf("impact: %d", w.Code)
	}
	for _, p := range []string{"/api/v1/objects/" + anID, "/api/v1/topology/map?level=global", "/api/v1/schema"} {
		if w := f.do("GET", p, "a"); w.Code != 200 {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}
	// A refused caller never consumes a bucket: nobody's, and not the address's.
	for i := 0; i < 5; i++ {
		f.do("GET", "/api/v1/search?q=x", "none")
		f.do("GET", "/api/v1/search?q=x", "weak")
		f.do("GET", "/api/v1/search?q=x", "")
	}
	// Bob shares the address: one token of the address bucket is left (two of three were
	// taken by Ann, a third was refused by her own bucket), then it stops him.
	if w := f.do("GET", "/api/v1/search?q=x", "b"); w.Code != 200 {
		t.Fatalf("bob's first search: %d", w.Code)
	}
	if w := f.do("GET", "/api/v1/search?q=x", "b"); w.Code != 429 {
		t.Fatalf("address bucket: %d", w.Code)
	}
	// The clock refills both.
	f.now = f.now.Add(10 * time.Second)
	if w := f.do("GET", "/api/v1/search?q=x", "b"); w.Code != 200 {
		t.Errorf("after a while: %d", w.Code)
	}
}

func TestInventoryAddressFromAnUntrustedForwardedFor(t *testing.T) {
	cfg := *mfa
	cfg.PerPerson, cfg.PerAddress = LimitBucket{Rate: 1, Burst: 10}, LimitBucket{Rate: 1, Burst: 1}
	f := newInventoryFixture(t, &cfg, map[string]Grant{"a": strong("ann", ActionRead), "b": strong("bob", ActionRead)})
	get := func(tok, xff string) int {
		r := httptest.NewRequest("GET", "/api/v1/search?q=x", nil)
		r.RemoteAddr = "192.0.2.10:1"
		r.Header.Set("X-Forwarded-For", xff)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		f.gate.ServeHTTP(w, r)
		return w.Code
	}
	if get("a", "203.0.113.1") != 200 || get("b", "203.0.113.2") != 429 {
		t.Error("a header from a peer nobody trusts gave the caller another address")
	}
}

func TestInventoryClampsTheLimit(t *testing.T) {
	cfg := *mfa
	cfg.MaxPage = 20
	f := newInventoryFixture(t, &cfg, map[string]Grant{"a": strong("ann", ActionRead)})
	for q, want := range map[string]string{"limit=1000": "20", "limit=20": "20", "limit=7": "7", "": "20", "limit=9999999999": "20"} {
		var got struct{ Limit string }
		w := f.do("GET", "/api/v1/objects/"+anID+"/history?"+q, "a")
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
			t.Fatal(w.Code, err)
		}
		if got.Limit != want {
			t.Errorf("%q: limit %q, want %q", q, got.Limit, want)
		}
	}
	small := *mfa
	small.MaxPage = 10
	f = newInventoryFixture(t, &small, map[string]Grant{"a": strong("ann", ActionRead)})
	var got struct{ Limit string }
	_ = json.Unmarshal(f.do("GET", "/api/v1/objects", "a").Body.Bytes(), &got)
	if got.Limit != "10" {
		t.Errorf("a default page above max_page: limit %q", got.Limit)
	}
}

type failingAuditor struct{ err error }

func (a failingAuditor) Record(_ context.Context, _ AuditEntry) error { return a.err }

func TestInventoryJournal(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"a": strong("ann", ActionRead), "none": strong("nora", ActionDeskUse)})
	f.do("GET", "/api/v1/objects/"+anID, "a")
	f.do("GET", "/api/v1/objects/"+anID+"/series/keys", "a")
	f.do("GET", "/api/v1/search?q=password-of-the-vault", "a")
	f.do("GET", "/api/v1/objects/"+missingID, "none")
	byAction := map[string][]AuditEntry{}
	for _, e := range f.audit.Entries() {
		byAction[e.Action] = append(byAction[e.Action], e)
	}
	if r := byAction["inventory.read"]; len(r) != 1 || r[0].Target != anID || r[0].Actor != "ann" || r[0].Details["source"] != "portal" {
		t.Errorf("reads: %+v", r)
	}
	s := byAction["inventory.search"]
	if len(s) != 1 || s[0].Details["count"] != 3 || len(s[0].Details["query_sha256"].(string)) != 16 {
		t.Fatalf("searches: %+v", s)
	}
	for _, e := range f.audit.Entries() {
		if b, _ := json.Marshal(e); strings.Contains(string(b), "vault") {
			t.Errorf("the text of a query is in the journal: %s", b)
		}
	}
	if r := byAction[journalRefused]; len(r) != 1 || r[0].Outcome != OutcomeDenied || r[0].Details["reason"] != "no read role" || r[0].Actor != "nora" {
		t.Errorf("refusals: %+v", r)
	}
	if len(byAction) != 3 {
		t.Errorf("entries: %v", byAction)
	}
}

// A journal that cannot be written does not stop a read.
func TestInventoryReadSurvivesAJournalFailure(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"a": strong("ann", ActionRead)})
	f.srv.audit = failingAuditor{errors.New("disk full")}
	f.gate = PortalGate(f.srv.PortalHandler(), nil)
	if w := f.do("GET", "/api/v1/objects/"+anID, "a"); w.Code != 200 {
		t.Errorf("%d", w.Code)
	}
}

type countingLoader struct{ loads int }

func (l *countingLoader) PresentObjects(context.Context) ([]*store.Object, error) {
	l.loads++
	return nil, nil
}
func (l *countingLoader) PresentRelations(context.Context) ([]store.Relation, error) { return nil, nil }

// The portal role tells its graph nothing: a map request reloads it when it is older than
// MapMaxStale, and not more often.
func TestPortalGraphIsPolled(t *testing.T) {
	for _, polled := range []bool{true, false} {
		ld := &countingLoader{}
		now := t1
		srv, err := New(Config{Engine: &reconcile.Engine{Store: &store.Store{}, Schema: schema.Builtin},
			Authorizer: &StaticAuthorizer{}, Auditor: &MemoryAuditor{}, Now: func() time.Time { return now },
			Graph: graph.NewCache(ld, schema.Builtin), GraphPolled: polled})
		if err != nil {
			t.Fatal(err)
		}
		c := &call{s: srv, r: httptest.NewRequest("GET", "/", nil)}
		for _, step := range []time.Duration{0, 5 * time.Second, 6 * time.Second, time.Second, 20 * time.Second} {
			now = now.Add(step)
			if _, err := srv.mapSnapshot(c); err != nil {
				t.Fatal(err)
			}
		}
		// t=0 loads; t=5 and t=11 (after the first poll at t=0: 11s >= 10s) reload once; t=12
		// is too soon; t=32 reloads.
		want := 1
		if polled {
			want = 3
		}
		if ld.loads != want {
			t.Errorf("polled=%v: %d loads, want %d", polled, ld.loads, want)
		}
	}
}

// Every answer of the listener carries the headers of a public site: the API's, whatever its
// status, the page, an asset and the 404 of a path off the list.
func TestPortalSecurityHeaders(t *testing.T) {
	cfg := *mfa
	cfg.PerPerson = LimitBucket{Rate: 1, Burst: 1}
	f := newInventoryFixture(t, &cfg, map[string]Grant{"a": strong("ann", ActionRead), "none": strong("nora", ActionDeskUse),
		"weak": withProof(person("wes", ActionRead), Proof{ACR: "pwd"})})
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // a static file keeps its rule
		_, _ = io.WriteString(w, "ui")
	})
	const csp = "default-src 'none'; frame-ancestors 'none'"
	h := PortalSecurity(csp, PortalGate(f.srv.PortalHandler(), ui))
	get := func(path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "192.0.2.10:1"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// In order: the 429 needs the 200 before it, which spent the one token of the bucket.
	for _, tc := range []struct {
		name, path, token string
		code              int
	}{
		{"200", "/api/v1/search?q=x", "a", 200}, {"429", "/api/v1/search?q=x", "a", 429},
		{"401", "/api/v1/search?q=x", "", 401}, {"403 role", "/api/v1/search?q=x", "none", 403},
		{"403 proof", "/api/v1/search?q=x", "weak", 403}, {"404 api", "/api/v1/whohad", "a", 404},
		{"404 off the list", "/metrics", "", 404}, {"page", "/portal", "", 200}, {"asset", "/assets/x.js", "", 200},
	} {
		name := tc.name
		w := get(tc.path, tc.token)
		if w.Code != tc.code {
			t.Fatalf("%s: %d, want %d", name, w.Code, tc.code)
		}
		hd := w.Header()
		for k, want := range map[string]string{"Content-Security-Policy": csp, "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff"} {
			if hd.Get(k) != want {
				t.Errorf("%s: %s = %q", name, k, hd.Get(k))
			}
		}
		if !strings.Contains(hd.Get("Strict-Transport-Security"), "max-age=") {
			t.Errorf("%s: no HSTS", name)
		}
		if strings.HasPrefix(tc.path, "/api/") {
			if hd.Get("Cache-Control") != "no-store" || !slices.Contains(hd.Values("Vary"), "Authorization") {
				t.Errorf("%s: Cache-Control %q, Vary %v", name, hd.Get("Cache-Control"), hd.Values("Vary"))
			}
		} else if name == "asset" && !strings.Contains(hd.Get("Cache-Control"), "immutable") {
			t.Errorf("an asset lost its cache rule: %q", hd.Get("Cache-Control"))
		}
	}
}

// ticketsDesk records the query the list of tickets is asked.
type ticketsDesk struct {
	Desk
	got   DeskTicketQuery
	calls int
}

func (d *ticketsDesk) Tickets(_ context.Context, _ DeskCaller, q DeskTicketQuery) ([]DeskTicketSummary, int, error) {
	d.got, d.calls = q, d.calls+1
	return []DeskTicketSummary{}, 0, nil
}

func (d *ticketsDesk) Membership(context.Context, DeskCaller) (*DeskMembership, error) {
	return nil, nil
}

// /me says whether the caller reads the inventory, only where it is served; the filter of the
// tickets by object is the inventory's business: without read, the inventory's refusal; with
// it, the query reaches the desk; and a caller without read lists tickets as before.
func TestMeAndTheTicketsOfAnObject(t *testing.T) {
	restricted := strong("rita", ActionRead, ActionDeskUse)
	restricted.Types = []string{"rack"}
	f := newInventoryFixture(t, mfa, map[string]Grant{"full": strong("ann", ActionRead, ActionDeskUse),
		"clerk": strong("clem", ActionDeskUse), "types": restricted})
	d := &ticketsDesk{}
	f.srv.desk = d
	f.gate = PortalGate(f.srv.PortalHandler(), nil)

	inventory := func(tok string) any {
		var me map[string]any
		w := f.do("GET", "/api/v1/me", tok)
		if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", tok, w.Code, w.Body)
		}
		return me["inventory"]
	}
	if inventory("full") != true || inventory("clerk") != false || inventory("types") != false {
		t.Error("/me on the portal listener does not say who reads the inventory")
	}
	// Where the inventory is not served, the field is absent.
	off := newInventoryFixture(t, nil, map[string]Grant{"full": strong("ann", ActionRead)})
	if w := off.do("GET", "/api/v1/me", "full"); strings.Contains(w.Body.String(), "inventory") {
		t.Errorf("inventory not served: %s", w.Body)
	}

	w := f.do("GET", "/api/v1/desk/tickets?object="+anID, "full")
	if w.Code != 200 || d.got.Object != anID {
		t.Fatalf("with read: %d %s, query %+v", w.Code, w.Body, d.got)
	}
	w = f.do("GET", "/api/v1/desk/tickets?object=not-an-id", "full")
	if w.Code != 400 {
		t.Errorf("not an id: %d", w.Code)
	}
	d.calls = 0
	var first string
	for _, tok := range []string{"clerk", "types"} {
		for _, id := range []string{anID, missingID} {
			w := f.do("GET", "/api/v1/desk/tickets?object="+id, tok)
			if w.Code != 403 {
				t.Fatalf("%s without read: %d %s", tok, w.Code, w.Body)
			}
			if first == "" {
				first = w.Body.String()
			}
			if w.Body.String() != first {
				t.Errorf("the refusal varies: %s / %s", w.Body, first)
			}
		}
	}
	if first != f.do("GET", "/api/v1/objects/"+anID, "clerk").Body.String() {
		t.Error("the refusal of the filter is not the inventory's")
	}
	if d.calls != 0 {
		t.Error("the desk was asked")
	}
	// Somebody who handles tickets and cannot read sees no change.
	if w := f.do("GET", "/api/v1/desk/tickets", "clerk"); w.Code != 200 || d.got.Object != "" || d.calls != 1 {
		t.Errorf("without the filter: %d, query %+v", w.Code, d.got)
	}
}

func TestInventoryAddressRefusalKeepsThePersonsToken(t *testing.T) {
	cfg := *mfa
	cfg.PerPerson, cfg.PerAddress = LimitBucket{Rate: 0.001, Burst: 2}, LimitBucket{Rate: 1, Burst: 1}
	f := newInventoryFixture(t, &cfg, map[string]Grant{"a": strong("ann", ActionRead)})
	if w := f.do("GET", "/api/v1/search?q=x", "a"); w.Code != 200 {
		t.Fatalf("first: %d", w.Code)
	}
	if w := f.do("GET", "/api/v1/search?q=x", "a"); w.Code != 429 {
		t.Fatalf("address bucket: %d", w.Code)
	}
	f.now = f.now.Add(2 * time.Second)
	if w := f.do("GET", "/api/v1/search?q=x", "a"); w.Code != 200 {
		t.Errorf("the refused request spent the person's token: %d", w.Code)
	}
}

func TestInventoryJournalHashCoversTheWholeQuery(t *testing.T) {
	f := newInventoryFixture(t, mfa, map[string]Grant{"a": strong("ann", ActionRead)})
	f.do("GET", "/api/v1/objects?type=a", "a")
	f.do("GET", "/api/v1/objects?type=b", "a")
	f.do("GET", "/api/v1/objects?type=b", "a")
	var hashes []string
	for _, e := range f.audit.Entries() {
		if e.Action == "inventory.search" {
			hashes = append(hashes, e.Details["query_sha256"].(string))
		}
	}
	if len(hashes) != 3 || hashes[0] == hashes[1] || hashes[1] != hashes[2] {
		t.Errorf("hashes: %v", hashes)
	}
}

type atomicLoader struct{ loads atomic.Int32 }

func (l *atomicLoader) PresentObjects(context.Context) ([]*store.Object, error) {
	l.loads.Add(1)
	time.Sleep(20 * time.Millisecond) // long enough for the others to arrive during the reload
	return nil, nil
}
func (l *atomicLoader) PresentRelations(context.Context) ([]store.Relation, error) { return nil, nil }

// Requests that arrive while a poll reloads the graph keep the previous snapshot: the graph is
// read once, not once per request.
func TestPortalGraphPollIsOneReloadUnderConcurrency(t *testing.T) {
	ld := &atomicLoader{}
	var mu sync.Mutex
	now := t1
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	srv, err := New(Config{Engine: &reconcile.Engine{Store: &store.Store{}, Schema: schema.Builtin},
		Authorizer: &StaticAuthorizer{}, Auditor: &MemoryAuditor{}, Now: clock,
		Graph: graph.NewCache(ld, schema.Builtin), GraphPolled: true})
	if err != nil {
		t.Fatal(err)
	}
	c := &call{s: srv, r: httptest.NewRequest("GET", "/", nil)}
	if _, err := srv.mapSnapshot(c); err != nil { // first load
		t.Fatal(err)
	}
	before := ld.loads.Load()
	mu.Lock()
	now = now.Add(11 * time.Second)
	mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if snap, err := srv.mapSnapshot(&call{s: srv, r: httptest.NewRequest("GET", "/", nil)}); err != nil || snap == nil {
				t.Errorf("snapshot %v, %v", snap, err)
			}
		}()
	}
	wg.Wait()
	if n := ld.loads.Load() - before; n != 1 {
		t.Errorf("%d reloads for one poll, want 1", n)
	}
}
