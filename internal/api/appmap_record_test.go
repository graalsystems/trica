package api_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/appmap"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// appWebFixture: four applications with every kind of link between them: one
// declared and evidenced (shop > billing), one declared that nothing shows
// (shop > identity), and two that evidence alone shows.
func (e *env) appWebFixture() {
	d := sdk.NewBatch("declaration:apps", sdk.ScopePartial)
	d.Confidence = sdk.Declared
	d.Object("team-web", "team").Identify("name", "team-web")
	for _, a := range []struct{ ref, display, domain, criticality, hosting, owner string }{
		{"shop", "Shop", "commerce", "high", "self", "team-web"},
		{"billing", "Billing", "finance", "critical", "self", ""},
		{"identity", "Identity", "platform", "critical", "saas", ""},
		{"reports", "Reports", "finance", "low", "self", ""},
	} {
		o := d.Object(a.ref, "application").Identify("name", a.ref).
			Set("display_name", a.display).Set("domain", a.domain).Set("criticality", a.criticality).Set("hosting", a.hosting)
		if a.owner != "" {
			o.Set("owner", a.owner)
		}
		d.Object(a.ref+"-api", "component").In(a.ref).Identify("name", "api")
	}
	d.Relate("depends_on", "shop", "billing")
	d.Relate("depends_on", "shop", "identity")
	e.apply(d)

	c := sdk.NewBatch("kubernetes:test", sdk.ScopePartial)
	c.Confidence = sdk.Deduced
	instance := func(app, env, health string) {
		ref := app + "-" + env
		c.Object(ref, "component_instance").Identify("key", app+"/api/"+env+"/x").Set("environment", env).Set("health", health).In(app + "-api")
		c.Object(app+"-api", "component").Identify("name", "api").In(app)
		c.Object(app, "application").Identify("name", app)
	}
	instance("shop", "prod", "Degraded")
	instance("shop", "dev", "Healthy")
	instance("billing", "prod", "Healthy")
	instance("reports", "prod", "Healthy")
	evidence := func(from, to, kind, level, reason string) {
		r := c.Relate("relies_on", from, to)
		r.Attributes["evidence"] = []string{kind}
		r.Attributes["level"] = level
		r.Attributes["reasons"] = []string{reason}
	}
	c.Object("identity", "application").Identify("name", "identity")
	evidence("shop-prod", "billing-prod", "registry", "low", "image from registry.example.org")
	evidence("billing-prod", "identity", "argocd_resource", "medium", "a resource of the identity application")
	evidence("reports-prod", "billing-prod", "network_policy", "high", "egress allowed to the billing namespace")
	e.apply(c)
}

// TestApplicationMapRecordedForTheUI writes (TRICA_UPDATE_APPMAP=1) and checks
// the answers the UI's tests replay, so the web and the server cannot drift.
func TestApplicationMapRecordedForTheUI(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.appWebFixture()
	// Ids are random: name them by what they are. The server orders what it
	// answers by display name, so nothing else moves from run to run.
	pairs := []string{}
	for ref, id := range e.ids {
		pairs = append(pairs, id, "<"+ref+">")
	}
	ren := strings.NewReplacer(pairs...)
	rec := map[string]appmap.Map{}
	for name, q := range map[string]string{"all": "", "undeclared": "filter=undeclared", "unevidenced": "filter=unevidenced", "focus": "id=" + e.ids["billing"]} {
		r := e.get("/api/v1/applications/map?"+q, tokAdmin)
		wantStatus(t, r, 200)
		var m appmap.Map
		if err := json.Unmarshal([]byte(ren.Replace(string(r.Body))), &m); err != nil {
			t.Fatal(err)
		}
		rec[name] = m
	}
	recorded(t, filepath.Join("..", "..", "web", "src", "applications", "testdata", "appmap-api.json"), "TRICA_UPDATE_APPMAP", rec)

	// What the card of an application asks of GET /impact.
	r := e.get("/api/v1/impact?types=application&objects="+e.ids["billing"], tokAdmin)
	wantStatus(t, r, 200)
	var impact api.ImpactView
	if err := json.Unmarshal([]byte(ren.Replace(string(r.Body))), &impact); err != nil {
		t.Fatal(err)
	}
	recorded(t, filepath.Join("..", "..", "web", "src", "applications", "testdata", "impact-api.json"), "TRICA_UPDATE_APPMAP", impact)
}

// recorded compares v, as indented JSON, with the file the web tests read, or
// writes it when the variable is 1.
func recorded(t *testing.T, path, variable string, v any) {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(variable) == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (record it with %s=1)", err, variable)
	}
	if string(have) != buf.String() {
		t.Fatalf("%s drifted from the API: run the test with %s=1 and review the diff", path, variable)
	}
}
