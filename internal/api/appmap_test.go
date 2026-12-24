package api_test

import (
	"fmt"
	"testing"

	"github.com/graalsystems/trica/internal/appmap"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// appFixture declares two applications with a dependency and collects, like a
// collector would, the instances behind them and the evidence of their links.
func (e *env) appFixture() {
	d := sdk.NewBatch("declaration:apps", sdk.ScopePartial)
	d.Confidence = sdk.Declared
	for _, name := range []string{"shop", "billing", "tool"} {
		d.Object(name, "application").Identify("name", name)
		d.Object(name+"-api", "component").In(name).Identify("name", "api")
	}
	d.Relate("depends_on", "shop", "billing")
	e.apply(d)

	c := sdk.NewBatch("kubernetes:test", sdk.ScopePartial)
	c.Confidence = sdk.Deduced
	for _, name := range []string{"shop", "billing"} {
		c.Object(name+"-prod", "component_instance").Identify("key", name+"/api/prod/x").Set("environment", "prod").Set("health", "Healthy").
			In(name + "-api")
		c.Object(name+"-api", "component").Identify("name", "api").In(name)
		c.Object(name, "application").Identify("name", name)
	}
	c.Object("tool", "application").Identify("name", "tool")
	evidence := func(from, to string) {
		r := c.Relate("relies_on", from, to)
		r.Attributes["evidence"] = []string{"registry"}
		r.Attributes["level"] = "low"
		r.Attributes["reasons"] = []string{"image from registry.example.org"}
	}
	evidence("shop-prod", "billing-prod")
	evidence("billing-prod", "tool")
	e.apply(c)
}

func (e *env) appMap(token, query string) (appmap.Map, resp) {
	e.t.Helper()
	r := e.get("/api/v1/applications/map?"+query, token)
	var m appmap.Map
	if r.Status == 200 {
		r.json(e.t, &m)
	}
	return m, r
}

func TestApplicationMap(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.appFixture()
	show := func(m appmap.Map) string {
		names := map[string]string{}
		for _, a := range m.Applications {
			names[a.ID] = a.Name
		}
		var out []string
		for _, l := range m.Links {
			out = append(out, fmt.Sprintf("%s>%s declared=%t impact=%q evidence=%d members=%d", names[l.From], names[l.To], l.Declared, l.Impact, l.Evidence["registry"], len(l.Members)))
		}
		return fmt.Sprint(out)
	}
	for _, tc := range []struct{ query, want string }{
		{"", `[billing>tool declared=false impact="" evidence=1 members=0 shop>billing declared=true impact="to_from" evidence=1 members=0]`},
		{"evidence=false", `[shop>billing declared=true impact="to_from" evidence=0 members=0]`},
		{"filter=undeclared", `[billing>tool declared=false impact="" evidence=1 members=0]`},
		{"filter=unevidenced", `[]`},
		{"id=" + e.ids["shop"], `[shop>billing declared=true impact="to_from" evidence=1 members=2]`},
	} {
		m, r := e.appMap(tokReader, tc.query)
		wantStatus(t, r, 200)
		if got := show(m); got != tc.want {
			t.Errorf("%q: %s, want %s", tc.query, got, tc.want)
		}
	}
	m, _ := e.appMap(tokReader, "id="+e.ids["shop"])
	if l := m.Links[0]; l.Members[1].Source != "kubernetes:test" || fmt.Sprint(l.Members[1].Attributes["reasons"]) != "[image from registry.example.org]" {
		t.Errorf("members = %+v", l.Members)
	}

	for query, status := range map[string]int{
		"id=nope": 400, "evidence=maybe": 400, "filter=other": 400, "filter=undeclared&evidence=false": 400,
		"id=" + e.ids["sw"]: 404, "id=00000000-0000-0000-0000-000000000000": 404,
	} {
		_, r := e.appMap(tokReader, query)
		wantStatus(t, r, status)
	}
	// A reader limited to devices passes the test authoriser's first gate and
	// reads no application: not the list, not the counts, not the one asked.
	m, r := e.appMap(tokDevices, "")
	wantStatus(t, r, 200)
	if len(m.Applications) != 0 || len(m.Links) != 0 || m.Notes.Unresolved != 0 {
		t.Errorf("a reader of devices got %+v", m)
	}
	_, r = e.appMap(tokDevices, "id="+e.ids["shop"])
	wantStatus(t, r, 404)
}
