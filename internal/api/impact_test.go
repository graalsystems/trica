package api_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// impactFixture: a server running the instance of application a; application b
// declares that it needs a; an instance of application c only relies on a.
func (e *env) impactFixture() {
	b := sdk.NewBatch("declaration:impact", sdk.ScopePartial)
	b.Confidence = sdk.Declared
	b.Object("host", "device").Identify("name", "host-1").Set("role", "server")
	for _, name := range []string{"a", "b", "c"} {
		b.Object(name, "application").Identify("name", name)
		b.Object(name+"-api", "component").In(name).Identify("name", "api")
		b.Object(name+"-prod", "component_instance").In(name+"-api").Identify("key", name+"/api/prod/x")
	}
	b.Relate("runs_on", "a-prod", "host")
	b.Relate("depends_on", "b", "a")
	b.Relate("relies_on", "c-prod", "a").Attributes["evidence"] = []string{"registry"}
	e.apply(b)
}

func (e *env) impact(token, query string) (api.ImpactView, resp) {
	e.t.Helper()
	r := e.get("/api/v1/impact?"+query, token)
	var v api.ImpactView
	if r.Status == 200 {
		r.json(e.t, &v)
	}
	return v, r
}

func (e *env) affected(v api.ImpactView) []string {
	refs := map[string]string{}
	for ref, id := range e.ids {
		refs[id] = ref
	}
	out := []string{}
	for _, a := range v.Items {
		out = append(out, fmt.Sprintf("%s %s %s<%s", refs[a.ID], a.State, a.Rule, refs[a.Cause]))
	}
	return out
}

func TestImpactFollowsDeclarationsNotEvidence(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.impactFixture()
	v, r := e.impact(tokReader, "objects="+e.ids["host"])
	wantStatus(t, r, 200)
	// The instance, its application, the one that declares it needs it, and what
	// those applications hold. Nothing of c, which only relies on a.
	want := []string{"a-prod down runs_on<host", "a down instances<a-prod", "a-api down parent<a", "b down depends_on<a", "b-api down parent<b", "b-prod down parent<b-api"}
	if got := e.affected(v); !slices.Equal(got, want) {
		t.Errorf("affected = %q, want %q", got, want)
	}
	if v.Affected != 6 || v.Down != 6 || v.Degraded != 0 || v.Total != 6 || v.DownByType["application"] != 2 ||
		len(v.Failed) != 1 || v.Failed[0].Display != "host-1" {
		t.Errorf("summary = %+v", v)
	}
	v, _ = e.impact(tokReader, "objects="+e.ids["host"]+"&types=application&limit=1&offset=1")
	if got := e.affected(v); !slices.Equal(got, []string{"b down depends_on<a"}) || v.Total != 2 || v.Affected != 6 {
		t.Errorf("types and page: %q total %d affected %d", got, v.Total, v.Affected)
	}
}

func TestImpactTellsOnlyWhatTheCallerReads(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.impactFixture()
	e.auth.Tokens["t-apps"] = api.Grant{Principal: api.Principal{Subject: "kim", Kind: api.KindUser},
		Actions: []string{api.ActionRead}, Types: []string{"application", "device"}}
	v, r := e.impact("t-apps", "objects="+e.ids["host"])
	wantStatus(t, r, 200)
	// The instance between the host and a is neither listed, counted nor
	// named as a's cause.
	want := []string{"a down instances<", "b down depends_on<a"}
	if got := e.affected(v); !slices.Equal(got, want) || v.Affected != 2 || v.Down != 2 || v.DownByType["component_instance"] != 0 {
		t.Errorf("affected = %q %+v", got, v)
	}
	if strings.Contains(string(r.Body), e.ids["a-prod"]) {
		t.Errorf("an unreadable id in the answer: %s", r.Body)
	}
	// An object outside the grant is as unknown, failed or anchor.
	for _, q := range []string{
		"objects=" + e.ids["a-prod"],
		"objects=" + e.ids["host"] + "," + e.ids["a-prod"],
		"objects=" + e.ids["host"] + "&anchors=" + e.ids["a-prod"],
	} {
		_, r := e.impact("t-apps", q)
		wantStatus(t, r, 404)
	}
}

func TestImpactRefusals(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("00000000-0000-0000-0000-%012d", i)
	}
	sw := e.ids["sw"]
	for q, status := range map[string]int{
		"": 400, "objects=": 400, "objects=nope": 400, "objects=" + strings.Join(many, ","): 400,
		"objects=" + sw + "&anchors=" + strings.Join(many, ","): 400, "objects=" + sw + "&types=nothing": 400,
		"objects=" + sw + "&limit=0": 400, "objects=" + many[0]: 404, "objects=" + sw + "&anchors=" + many[0]: 404,
		"objects=" + sw: 200,
	} {
		_, r := e.impact(tokReader, q)
		wantStatus(t, r, status)
	}
}
