package appmap_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/appmap"
	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
)

// world builds snapshots with readable ids: an object's id is its name.
type world struct {
	objs []*store.Object
	rels []store.Relation
}

func (w *world) add(id, typ, parent string, attrs map[string]any) {
	o := &store.Object{ID: id, Type: typ, Display: id, Status: "active", Attrs: attrs}
	if parent != "" {
		o.ParentID = &parent
	}
	w.objs = append(w.objs, o)
}

func (w *world) rel(typ, from, to string) {
	w.rels = append(w.rels, store.Relation{Type: typ, FromID: from, ToID: to, Source: "declaration:test", Confidence: "declared"})
}

func (w *world) relies(from, to, level string, evidence ...any) {
	w.rels = append(w.rels, store.Relation{Type: "relies_on", FromID: from, ToID: to, Source: "kubernetes:test", Confidence: "deduced",
		Attrs: map[string]any{"evidence": evidence, "level": level, "reasons": []any{"because"}}})
}

func (w *world) snapshot() *graph.Snapshot { return graph.Build(w.objs, w.rels, schema.Builtin()) }

// lab: shop calls and depends on billing, and is seen using it; billing is
// seen using the deployment tool, which nothing declares; payroll depends on
// the directory, which nothing shows.
func lab() *world {
	w := &world{}
	w.add("shop", "application", "", map[string]any{"name": "shop", "domain": "sales", "criticality": "high", "hosting": "self", "owner": "core"})
	w.add("billing", "application", "", map[string]any{"name": "billing", "owner": "owner@example.org"})
	w.add("tool", "application", "", map[string]any{"name": "tool"})
	w.add("payroll", "application", "", map[string]any{"name": "payroll"})
	w.add("directory", "application", "", map[string]any{"name": "directory", "hosting": "saas"})
	w.add("core", "team", "", nil)
	w.add("shop-api", "component", "shop", nil)
	w.add("billing-api", "component", "billing", nil)
	w.add("shop-prod", "component_instance", "shop-api", map[string]any{"environment": "prod", "health": "Healthy"})
	w.add("shop-dev", "component_instance", "shop-api", map[string]any{"environment": "dev", "health": "Degraded"})
	w.add("billing-prod", "component_instance", "billing-api", map[string]any{"environment": "prod"})
	w.add("billing-pod", "workload", "", nil)
	w.add("billing-url", "endpoint", "", nil)
	w.add("lonely", "workload", "", nil)
	w.add("srv", "device", "", nil)

	w.rel("owned_by", "shop", "core")
	w.rel("runs_on", "billing-prod", "billing-pod")
	w.rel("exposed_by", "billing-prod", "billing-url")
	w.rel("depends_on", "shop", "billing")
	w.rel("calls", "shop-prod", "billing-url")
	w.relies("shop-prod", "billing-prod", "low", "registry")
	w.relies("shop-dev", "billing-url", "high", "ingress", "argocd_resource")
	w.relies("billing-pod", "tool", "medium", "argocd_application")
	w.rel("depends_on", "payroll", "directory")
	w.relies("shop-prod", "shop-api", "low", "registry") // inside one application
	w.rel("depends_on", "shop", "srv")                   // not an application
	w.relies("lonely", "tool", "low", "registry")        // a workload of none
	return w
}

const all = "all"

// allowFor is the rights of the test authoriser for one grant: every type
// when types is nil, else those only, optionally in one site only.
func allowFor(types, sites []string) func(string, string) bool {
	a := &api.StaticAuthorizer{Tokens: map[string]api.Grant{
		all: {Principal: api.Principal{Subject: all, Kind: api.KindUser}, Actions: []string{api.ActionRead}, Types: types, Sites: sites},
	}}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+all)
	p, err := a.Principal(r)
	if err != nil {
		panic(err)
	}
	return func(typ, site string) bool { return a.Allow(p, api.ActionRead, typ, site) }
}

func compute(t *testing.T, w *world, opt appmap.Options) *appmap.Map {
	t.Helper()
	if opt.Allow == nil {
		opt.Allow = allowFor(nil, nil)
	}
	m, err := appmap.IndexOf(w.snapshot()).Map(opt)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func pairs(m *appmap.Map) string {
	var out []string
	for _, l := range m.Links {
		out = append(out, l.From+">"+l.To)
	}
	return strings.Join(out, " ")
}

func names(m *appmap.Map) string {
	var out []string
	for _, a := range m.Applications {
		out = append(out, a.ID)
	}
	return strings.Join(out, " ")
}

func link(t *testing.T, m *appmap.Map, from, to string) appmap.Link {
	t.Helper()
	for _, l := range m.Links {
		if l.From == from && l.To == to {
			return l
		}
	}
	t.Fatalf("no link %s>%s in %q", from, to, pairs(m))
	return appmap.Link{}
}

func app(t *testing.T, m *appmap.Map, id string) appmap.App {
	t.Helper()
	for _, a := range m.Applications {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no application %s in %q", id, names(m))
	return appmap.App{}
}

func TestMapRollsRelationsUpToApplications(t *testing.T) {
	m := compute(t, lab(), appmap.Options{})
	if got, want := names(m), "billing directory payroll shop tool"; got != want {
		t.Errorf("applications = %q, want %q", got, want)
	}
	if got, want := pairs(m), "billing>tool payroll>directory shop>billing"; got != want {
		t.Fatalf("links = %q, want %q (no link inside an application)", got, want)
	}
	// Declared and evidence between the same two applications are one link.
	l := link(t, m, "shop", "billing")
	if fmt.Sprint(l.Kinds) != "map[calls:1 depends_on:1 relies_on:2]" || !l.Declared || l.Impact != schema.ImpactToFrom ||
		fmt.Sprint(l.Evidence) != "map[argocd_resource:1 ingress:1 registry:1]" || l.Level != "high" || l.Confidence != "declared" || l.Members != nil {
		t.Errorf("shop>billing = %+v", l)
	}
	// Through a workload, and evidence only: no impact.
	l = link(t, m, "billing", "tool")
	if l.Declared || l.Impact != "" || l.Level != "medium" || l.Confidence != "deduced" {
		t.Errorf("billing>tool = %+v", l)
	}
	a := app(t, m, "shop")
	if a.Name != "shop" || a.Domain != "sales" || a.Criticality != "high" || a.Hosting != "self" || a.Owner != "core" ||
		fmt.Sprint(a.Instances) != "map[dev:1 prod:1]" || a.Health != "Degraded" || a.LinksOut != 1 || a.LinksIn != 0 {
		t.Errorf("shop = %+v", a)
	}
	if a := app(t, m, "billing"); a.Owner != "owner@example.org" || a.Health != "" || a.LinksIn != 1 || a.LinksOut != 1 {
		t.Errorf("billing = %+v", a)
	}
	// The device and the workload nothing runs on.
	if m.Notes.Unresolved != 2 {
		t.Errorf("unresolved = %d, want 2", m.Notes.Unresolved)
	}
}

func TestMapFilters(t *testing.T) {
	for _, tc := range []struct {
		opt  appmap.Options
		want string
	}{
		{appmap.Options{Filter: appmap.FilterUndeclared}, "billing>tool"},
		{appmap.Options{Filter: appmap.FilterUnevidenced}, "payroll>directory"},
		{appmap.Options{DeclaredOnly: true}, "payroll>directory shop>billing"},
		{appmap.Options{DeclaredOnly: true, Filter: appmap.FilterUnevidenced}, "payroll>directory"},
	} {
		m := compute(t, lab(), tc.opt)
		if got := pairs(m); got != tc.want {
			t.Errorf("%+v: links = %q, want %q", tc.opt, got, tc.want)
		}
	}
	l := link(t, compute(t, lab(), appmap.Options{DeclaredOnly: true}), "shop", "billing")
	if fmt.Sprint(l.Kinds) != "map[calls:1 depends_on:1]" || len(l.Evidence) != 0 || l.Level != "" || l.Confidence != "declared" {
		t.Errorf("declared only = %+v", l)
	}
	for _, opt := range []appmap.Options{{Filter: "other"}, {Filter: appmap.FilterUndeclared, DeclaredOnly: true}} {
		opt.Allow = allowFor(nil, nil)
		if _, err := appmap.IndexOf(lab().snapshot()).Map(opt); !errors.Is(err, appmap.ErrFilter) {
			t.Errorf("%+v: err = %v, want ErrFilter", opt, err)
		}
	}
}

func TestMapFocusListsTheRelationsBehindEachLink(t *testing.T) {
	m := compute(t, lab(), appmap.Options{Focus: "billing"})
	if got, want := names(m), "billing shop tool"; got != want {
		t.Errorf("applications = %q, want the focus and what it is linked to %q", got, want)
	}
	if got, want := pairs(m), "billing>tool shop>billing"; got != want {
		t.Fatalf("links = %q, want %q", got, want)
	}
	l := link(t, m, "shop", "billing")
	var got []string
	for _, x := range l.Members {
		got = append(got, fmt.Sprintf("%s %s>%s %s %s %v", x.Type, x.From.ID, x.To.ID, x.Source, x.Confidence, x.Attributes["level"]))
	}
	want := []string{
		"calls shop-prod>billing-url declaration:test declared <nil>",
		"depends_on shop>billing declaration:test declared <nil>",
		"relies_on shop-dev>billing-url kubernetes:test deduced high",
		"relies_on shop-prod>billing-prod kubernetes:test deduced low",
	}
	if !slices.Equal(got, want) || l.MembersTotal != 4 {
		t.Errorf("members (%d) = %q", l.MembersTotal, got)
	}
	l = link(t, compute(t, lab(), appmap.Options{Focus: "billing", Members: 2}), "shop", "billing")
	if len(l.Members) != 2 || l.MembersTotal != 4 {
		t.Errorf("capped: %d of %d", len(l.Members), l.MembersTotal)
	}
	for _, id := range []string{"nothing", "srv"} {
		if _, err := appmap.IndexOf(lab().snapshot()).Map(appmap.Options{Focus: id, Allow: allowFor(nil, nil)}); !errors.Is(err, appmap.ErrNotFound) {
			t.Errorf("focus %s: err = %v", id, err)
		}
	}
}

func TestMapRightsOnMembersOwnerAndAggregates(t *testing.T) {
	read := func(t *testing.T, opt appmap.Options, types ...string) *appmap.Map {
		t.Helper()
		opt.Allow = allowFor(types, nil)
		return compute(t, lab(), opt)
	}
	t.Run("a reader of applications only", func(t *testing.T) {
		m := read(t, appmap.Options{}, "application")
		// Only what is declared between applications themselves: the calls
		// and every piece of evidence go through objects it cannot read.
		if got, want := pairs(m), "payroll>directory shop>billing"; got != want {
			t.Errorf("links = %q, want %q", got, want)
		}
		if l := link(t, m, "shop", "billing"); fmt.Sprint(l.Kinds) != "map[depends_on:1]" || len(l.Evidence) != 0 || l.Level != "" {
			t.Errorf("shop>billing = %+v", l)
		}
		for _, a := range m.Applications {
			if a.Owner != "" || len(a.Instances) != 0 || a.Health != "" {
				t.Errorf("%s gives what its reader cannot read: %+v", a.ID, a)
			}
		}
		if m.Notes.Unresolved != 0 {
			t.Errorf("unresolved = %d", m.Notes.Unresolved)
		}
		raw, err := json.Marshal(read(t, appmap.Options{Focus: "shop"}, "application"))
		if err != nil {
			t.Fatal(err)
		}
		for _, hidden := range []string{"shop-prod", "shop-dev", "billing-url", "billing-pod", "core", "because", "srv", "lonely"} {
			if strings.Contains(string(raw), hidden) {
				t.Errorf("%q leaks: %s", hidden, raw)
			}
		}
	})
	t.Run("instances without their component belong to nobody", func(t *testing.T) {
		m := read(t, appmap.Options{}, "application", "component_instance")
		if a := app(t, m, "shop"); len(a.Instances) != 0 || a.Health != "" {
			t.Errorf("shop = %+v", a)
		}
	})
	t.Run("an unreadable application is as unknown, and so are its links", func(t *testing.T) {
		if _, err := appmap.IndexOf(lab().snapshot()).Map(appmap.Options{Focus: "shop", Allow: allowFor([]string{"component"}, nil)}); !errors.Is(err, appmap.ErrNotFound) {
			t.Errorf("err = %v", err)
		}
		m := read(t, appmap.Options{}, "component")
		if names(m) != "" || len(m.Links) != 0 || m.Notes.Unresolved != 0 {
			t.Errorf("map = %+v", m)
		}
	})
	t.Run("a grant limited to a site reads nothing of no site", func(t *testing.T) {
		m := compute(t, lab(), appmap.Options{Allow: allowFor(nil, []string{"site-1"})})
		if names(m) != "" || len(m.Links) != 0 || m.Notes.Unresolved != 0 {
			t.Errorf("map = %+v", m)
		}
	})
}

// Whatever is granted, the map is the one of an inventory that holds only what
// the grant reads: no list, count or figure depends on anything else.
func TestMapTellsNothingOfWhatIsNotReadable(t *testing.T) {
	types := []string{"application", "component", "component_instance", "workload", "endpoint", "team", "device"}
	opts := []appmap.Options{
		{}, {DeclaredOnly: true}, {Filter: appmap.FilterUndeclared}, {Filter: appmap.FilterUnevidenced},
		{Focus: "shop"}, {Focus: "billing"}, {Focus: "billing", DeclaredOnly: true}, {Focus: "tool"},
	}
	answer := func(w *world, opt appmap.Options) string {
		m, err := appmap.IndexOf(w.snapshot()).Map(opt)
		if err != nil {
			return err.Error()
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for mask := 1; mask < 1<<len(types); mask++ {
		granted := map[string]bool{}
		for i, typ := range types {
			if mask&(1<<i) != 0 {
				granted[typ] = true
			}
		}
		list := slices.Sorted(maps.Keys(granted))
		full, pruned := lab(), lab()
		pruned.objs = slices.DeleteFunc(pruned.objs, func(o *store.Object) bool { return !granted[o.Type] })
		// The owner attribute of an application is the name of a team or of a
		// person: it goes with the right to read them.
		for _, o := range pruned.objs {
			if name, _ := o.Attrs["owner"].(string); name != "" {
				typ := "team"
				if strings.Contains(name, "@") {
					typ = "person"
				}
				if !granted[typ] {
					delete(o.Attrs, "owner")
				}
			}
		}
		for _, opt := range opts {
			opt.Allow = allowFor(list, nil)
			if got, want := answer(full, opt), answer(pruned, opt); got != want {
				t.Fatalf("grant %v, focus %q, filter %q, declared only %v:\n got  %s\n want %s", list, opt.Focus, opt.Filter, opt.DeclaredOnly, got, want)
			}
		}
	}
}
