package kubernetes

import (
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/graalsystems/trica/pkg/sdk"
)

var hosts = map[string]string{
	"mail.example.test":      "mail",
	"*.objects.example.test": "object storage",
	"files.example.test":     "files",
	"198.51.100.0/24":        "legacy",
	"198.51.100.7":           "ledger",
	"203.0.113.0/24":         "partner",
	"192.0.2.0/23":           "office",
}

var ciliumOptions = map[string]any{"links_cilium": true, "links_hosts": hosts}

// TestCiliumLinks: names and ranges of the egress rules, found in the table.
func TestCiliumLinks(t *testing.T) {
	const out = " [fqdn_policy] medium [CiliumNetworkPolicy shop/web-outside to "
	want := []string{
		fromWeb + " app/ledger" + out + "198.51.100.7/32]",
		fromWeb + " app/mail" + out + "mail.example.test]",
		fromWeb + " app/object-storage" + out + "*.objects.example.test]",
		fromWeb + " app/partner" + out + "203.0.113.16/28]",
		fromWorker + " app/mail [fqdn_policy] medium [CiliumNetworkPolicy shop/worker-outside to mail.example.test]",
	}
	b := collectLinks(t, ciliumOptions, FakeKubernetesVersion(Links131))
	if got := summary(t, b); !slices.Equal(got, want) {
		t.Errorf("links\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b.Scope != sdk.ScopeFull || len(b.Health.Warnings) != 0 {
		t.Errorf("scope %s, %v", b.Scope, b.Health.Warnings)
	}
}

// TestNetworkPolicyIPBlocks: the table applies to ipBlock too, as
// network_policy evidence; without it an ipBlock says nothing.
func TestNetworkPolicyIPBlocks(t *testing.T) {
	got := links(t, collectLinks(t, map[string]any{"links_network_policies": true, "links_hosts": hosts},
		FakeKubernetesVersion(Links131)))
	r := got[fromWeb+" app/office"]
	if r == nil || !slices.Equal(r.Attributes["evidence"].([]string), []string{"network_policy"}) ||
		!slices.Equal(r.Attributes["reasons"].([]string), []string{"NetworkPolicy shop/web-egress to 192.0.2.0/24"}) {
		t.Errorf("office: %+v", r)
	}
	if len(got) != 8 {
		t.Errorf("%d links, want the 7 between namespaces and this one", len(got))
	}
}

// TestEgressLinksMerge: both sources of one pair are one relation, and the cap
// is over them together.
func TestEgressLinksMerge(t *testing.T) {
	o := map[string]any{"links_network_policies": true, "links_cilium": true,
		"links_hosts": map[string]string{"mail.example.test": "payments"}}
	got := links(t, collectLinks(t, o, FakeKubernetesVersion(Links131)))
	r := got[fromWeb+" app/payments"]
	if r == nil || !slices.Equal(r.Attributes["evidence"].([]string), []string{"fqdn_policy", "network_policy"}) {
		t.Errorf("merged: %+v", r)
	}
	o["links_max_per_subject"] = 1
	b := collectLinks(t, o, FakeKubernetesVersion(Links131))
	// web: cache, database, payments; debug: cache, database; worker: cache,
	// database, payments.
	want := "egress rules: 5 links left out, of 3 subjects with more than links_max_per_subject (1)"
	if !slices.Contains(b.Health.Warnings, want) || len(links(t, b)) != 3 {
		t.Errorf("%v, %v", b.Health.Warnings, summary(t, b))
	}
}

// TestCiliumOptIn: nothing is listed without the option; a cluster without the
// CRD is healthy; a refused list and a malformed policy are not.
func TestCiliumOptIn(t *testing.T) {
	f := FakeKubernetesVersion(Links131)
	collectLinks(t, egressOptions, f)
	for _, r := range f.Requests() {
		if r.Resource == "ciliumnetworkpolicies" {
			t.Errorf("%s %s without the option", r.Verb, r.Resource)
		}
	}
	b := collectLinks(t, ciliumOptions, FakeKubernetesVersion(Links131).WithoutCilium())
	if b.Scope != sdk.ScopeFull || !b.Health.OK || len(b.Health.Warnings) != 0 || len(links(t, b)) != 0 {
		t.Errorf("without the CRD: scope %s, health %+v", b.Scope, b.Health)
	}
	b = collectLinks(t, ciliumOptions, FakeKubernetesVersion(Links131).Forbid("ciliumnetworkpolicies"))
	if b.Scope != sdk.ScopePartial || b.Health.OK {
		t.Errorf("refused: scope %s, health %+v", b.Scope, b.Health)
	}
	for name, body := range map[string]map[string]any{
		"spec":     {"spec": "no"},
		"specs":    {"specs": "no"},
		"egress":   {"spec": map[string]any{"egress": "no"}},
		"selector": {"spec": map[string]any{"endpointSelector": map[string]any{"matchExpressions": []any{map[string]any{"key": "a", "operator": "Like"}}}}},
	} {
		u := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "cilium.io/v2", "kind": "CiliumNetworkPolicy",
			"metadata": map[string]any{"name": "broken", "namespace": "shop"},
		}}
		for k, v := range body {
			u.Object[k] = v
		}
		b := collectLinks(t, ciliumOptions, FakeKubernetesVersion(Links131, u))
		if b.Scope != sdk.ScopePartial || len(links(t, b)) != 5 {
			t.Errorf("%s: scope %s, %d links: %s", name, b.Scope, len(links(t, b)), b.Health.Error)
		}
	}
}

// TestHostOptions: an entry that cannot be meant is refused, as is a table or
// a source that would do nothing.
func TestHostOptions(t *testing.T) {
	bad := []map[string]any{
		{"links_cilium": true},
		{"links_hosts": map[string]string{"a.example.test": "a"}},
	}
	for _, entries := range []map[string]string{
		{"a.example.test": " "},
		{"a.example.test": "platform"},
		{"https://a.example.test": "a"},
		{"a.example.test:443": "a"},
		{"198.51.100.0/33": "a"},
		{"198.51.100.300": "a"},
		{"0.0.0.0/0": "a"},
		{"*": "a"},
		{"a.example.test": "a", "A.Example.Test.": "b"},
		{"198.51.100.7": "a", "198.51.100.7/32": "b"},
	} {
		bad = append(bad, map[string]any{"links_cilium": true, "links_hosts": entries})
	}
	for _, o := range bad {
		o["cluster"] = "x"
		f := FakeKubernetes()
		if _, err := f.Collector(f.TargetWith("x", o)); err == nil {
			t.Errorf("accepted %v", o)
		}
	}
	table, err := newHostTable(map[string]string{"2001:db8::/32": "six", "2001:db8::1": "one"})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"2001:db8::1/128": "one", "2001:db8::2/128": "six", "2001::/16": "", "::/0": "", "no": ""} {
		if app, _ := table.cidr(in); app != want {
			t.Errorf("%s: %q, want %q", in, app, want)
		}
	}
}
