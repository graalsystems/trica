package kubernetes

import (
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/pkg/sdk"
)

const vsURL = "https://orion.internal.dev.example.test"

func collectDev(t *testing.T, o map[string]any, f *Fake) *sdk.Batch {
	t.Helper()
	o["cluster"] = "dev"
	c, err := f.Collector(f.TargetWith("dev", o))
	if err != nil {
		t.Fatal(err)
	}
	b := collecttest.Run(t, c)[0]
	if err := f.ReadOnly(); err != nil {
		t.Error(err)
	}
	return b
}

func virtualServer(name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "k8s.nginx.org/v1", "kind": "VirtualServer",
		"metadata": map[string]any{"name": name, "namespace": "orion"}, "spec": spec,
	}}
}

func exposedEndpoints(b *sdk.Batch) []string {
	var out []string
	for _, r := range b.Relations {
		if r.Type == "exposed_by" && strings.HasPrefix(r.To.Ref, "endpoint/") {
			out = append(out, r.From.Ref+" "+r.To.Ref)
		}
	}
	slices.Sort(out)
	return out
}

// TestVirtualServerEndpoints: a host of a VirtualServer whose upstreams reach
// an instance is an endpoint of it; the others are not.
func TestVirtualServerEndpoints(t *testing.T) {
	b := collectDev(t, map[string]any{"endpoints_nginx": true}, FakeKubernetesVersion(Dev131))
	want := []string{
		// The other upstream leads to pods of no application.
		"instance/orion/app/dev/orion endpoint/" + vsURL,
	}
	if got := exposedEndpoints(b); !slices.Equal(got, want) {
		t.Errorf("exposed %v, want %v", got, want)
	}
	wantAttrs(t, object(t, b, "endpoint/"+vsURL), map[string]any{"protocol": "https"})
	if n := count(b, "endpoint"); n != 1 {
		t.Errorf("%d endpoints", n)
	}
	if len(links(t, b)) != 0 {
		t.Error("a link without links_ingress")
	}
}

// TestIngressLinks: what an endpoint exposes relies on the ingress controller,
// whether an Ingress or a VirtualServer says so.
func TestIngressLinks(t *testing.T) {
	// Two VirtualServers of one instance are one relation with two reasons.
	f := FakeKubernetesVersion(Dev131, virtualServer("shop", map[string]any{
		"host": "shop.example.test", "upstreams": []any{map[string]any{"service": "orion"}}}))
	got := links(t, collectDev(t, map[string]any{"endpoints_nginx": true, "links_ingress": "Ingress NGINX"}, f))
	wantLink(t, got, "orion/app/dev/orion", "ingress-nginx", []string{"ingress"},
		"VirtualServer orion/orion", "VirtualServer orion/shop")
	if len(got) != 1 {
		t.Errorf("%d links, want 1", len(got))
	}
	// An Ingress needs no new read, and several findings are one relation.
	_, build := collectBuild(t, map[string]any{"links_ingress": "ingress-nginx"})
	wantLink(t, links(t, build), "argocd/server/build/argocd", "ingress-nginx", []string{"ingress"}, "Ingress argocd/argocd-server")
	// The controller does not rely on itself.
	self := collectDev(t, map[string]any{"endpoints_nginx": true, "links_ingress": "orion"}, FakeKubernetesVersion(Dev131))
	if n := len(links(t, self)); n != 0 {
		t.Errorf("%d links of the controller to itself", n)
	}
}

// TestVirtualServersOptIn: nothing is listed without the option; a cluster
// without the CRD is healthy; a refused list is not.
func TestVirtualServersOptIn(t *testing.T) {
	f := FakeKubernetesVersion(Dev131)
	b := collectDev(t, map[string]any{}, f)
	for _, r := range f.Requests() {
		if r.Resource == "virtualservers" {
			t.Errorf("%s %s without the option", r.Verb, r.Resource)
		}
	}
	if n := count(b, "endpoint"); n != 0 {
		t.Errorf("%d endpoints without the option", n)
	}
	o := map[string]any{"endpoints_nginx": true}
	if b := collectDev(t, o, FakeKubernetesVersion(Dev131).WithoutNginx()); b.Scope != sdk.ScopeFull || !b.Health.OK || len(b.Health.Warnings) != 0 {
		t.Errorf("without the CRD: scope %s, health %+v", b.Scope, b.Health)
	}
	if b := collectDev(t, o, FakeKubernetesVersion(Dev131).Forbid("virtualservers")); b.Scope != sdk.ScopePartial || b.Health.OK {
		t.Errorf("refused: scope %s, health %+v", b.Scope, b.Health)
	}
}

func TestVirtualServerMalformed(t *testing.T) {
	f := FakeKubernetesVersion(Dev131,
		virtualServer("a", map[string]any{"host": int64(1)}),
		virtualServer("b", map[string]any{"host": "x.example.test", "upstreams": "no"}),
		virtualServer("c", map[string]any{"host": "y.example.test", "upstreams": []any{"no"}}))
	b := collectDev(t, map[string]any{"endpoints_nginx": true}, f)
	if b.Scope != sdk.ScopePartial || len(exposedEndpoints(b)) != 1 {
		t.Errorf("scope %s, %v: %s", b.Scope, exposedEndpoints(b), b.Health.Error)
	}
}

func TestIngressLinkOptionRefused(t *testing.T) {
	f := FakeKubernetes()
	if _, err := f.Collector(f.TargetWith("x", map[string]any{"cluster": "x", "links_ingress": " - "})); err == nil {
		t.Error("accepted")
	}
}
