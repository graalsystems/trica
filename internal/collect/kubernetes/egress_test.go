package kubernetes

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/pkg/sdk"
)

var egressOptions = map[string]any{"links_network_policies": true}

func collectLinks(t *testing.T, options map[string]any, f *Fake) *sdk.Batch {
	t.Helper()
	o := map[string]any{"cluster": "dev", "environment": "dev"}
	for k, v := range options {
		o[k] = v
	}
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

// summary is every link of a batch: "from to evidence level reasons".
func summary(t *testing.T, b *sdk.Batch) []string {
	t.Helper()
	var out []string
	for k, r := range links(t, b) {
		out = append(out, fmt.Sprintf("%s %v %v %v", k, r.Attributes["evidence"], r.Attributes["level"], r.Attributes["reasons"]))
	}
	slices.Sort(out)
	return out
}

const (
	fromWeb    = "instance/shop/web/dev/shop"
	fromWorker = "instance/shop/worker/dev/shop"
	fromDebug  = "workload/shop/deployment/debug"
	toData     = " [network_policy] medium [NetworkPolicy shop/to-data to namespace data]"
	toPayments = " [network_policy] medium [NetworkPolicy shop/web-egress to namespace payments]"
)

// TestNetworkPolicyLinks: egress rules to other namespaces, and nothing else.
func TestNetworkPolicyLinks(t *testing.T) {
	want := []string{
		fromWeb + " app/cache" + toData,
		fromWeb + " app/database" + toData,
		// The pod selector of the peer leaves out the other application of
		// that namespace.
		fromWeb + " app/payments" + toPayments,
		fromWorker + " app/cache" + toData,
		fromWorker + " app/database" + toData,
		// A workload of no application is its own subject.
		fromDebug + " app/cache" + toData,
		fromDebug + " app/database" + toData,
	}
	slices.Sort(want)
	b := collectLinks(t, egressOptions, FakeKubernetesVersion(Links131))
	if got := summary(t, b); !slices.Equal(got, want) {
		t.Errorf("links\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b.Scope != sdk.ScopeFull || len(b.Health.Warnings) != 0 {
		t.Errorf("scope %s, %v", b.Scope, b.Health.Warnings)
	}
}

func egressPolicy(namespace, name string, peers ...networkingv1.NetworkPolicyPeer) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       networkingv1.NetworkPolicySpec{Egress: []networkingv1.NetworkPolicyEgressRule{{To: peers}}},
	}
}

func named(namespace string) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{
		MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace}}}
}

// TestNetworkPolicySubjects: the platform's instances yield to the others of
// a namespace, keep the evidence when they are alone, and are never a target.
func TestNetworkPolicySubjects(t *testing.T) {
	agent := func(namespace string) runtime.Object {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "agent", UID: "agent",
			Labels: map[string]string{"app.kubernetes.io/part-of": "platform"}}}
		d.Spec.Template.Labels = map[string]string{"app": "agent"}
		return d
	}
	b := collectLinks(t, egressOptions, FakeKubernetesVersion(Links131, agent("shop")))
	for k := range links(t, b) {
		if strings.HasPrefix(k, "instance/platform/") {
			t.Errorf("the platform beside the tenant: %s", k)
		}
	}
	// Alone under its selector, it is the subject.
	p := egressPolicy("shop", "agent-out", named("payments"))
	p.Spec.PodSelector.MatchLabels = map[string]string{"app": "agent"}
	got := links(t, collectLinks(t, egressOptions, FakeKubernetesVersion(Links131, agent("shop"), p)))
	for _, app := range []string{"payments", "backoffice"} {
		if got["instance/platform/agent/dev/shop app/"+app] == nil {
			t.Errorf("the platform alone does not rely on %s", app)
		}
	}
	// And never a target.
	got = links(t, collectLinks(t, egressOptions, FakeKubernetesVersion(Links131, agent("data"))))
	for k := range got {
		if strings.HasSuffix(k, " app/platform") {
			t.Errorf("a link to the platform: %s", k)
		}
	}
}

// TestNetworkPolicyCap: the links over the cap are left out, counted and said.
func TestNetworkPolicyCap(t *testing.T) {
	b := collectLinks(t, map[string]any{"links_network_policies": true, "links_max_per_subject": 1},
		FakeKubernetesVersion(Links131))
	got := links(t, b)
	if len(got) != 3 || got[fromWeb+" app/cache"] == nil || got[fromDebug+" app/cache"] == nil {
		t.Errorf("kept %v", summary(t, b))
	}
	want := "egress rules: 4 links left out, of 3 subjects with more than links_max_per_subject (1)"
	if !slices.Contains(b.Health.Warnings, want) || !b.Health.OK || b.Scope != sdk.ScopeFull {
		t.Errorf("health %+v", b.Health)
	}
}

// TestNetworkPoliciesOptIn: nothing is listed without the option; a refused
// list makes the run partial; a negative cap is refused.
func TestNetworkPoliciesOptIn(t *testing.T) {
	f := FakeKubernetesVersion(Links131)
	b := collectLinks(t, map[string]any{}, f)
	for _, r := range f.Requests() {
		if r.Resource == "networkpolicies" {
			t.Errorf("%s %s without the option", r.Verb, r.Resource)
		}
	}
	if n := len(links(t, b)); n != 0 {
		t.Errorf("%d links without the option", n)
	}
	b = collectLinks(t, egressOptions, FakeKubernetesVersion(Links131).Forbid("networkpolicies"))
	if b.Scope != sdk.ScopePartial || b.Health.OK {
		t.Errorf("refused: scope %s, health %+v", b.Scope, b.Health)
	}
	f = FakeKubernetes()
	if _, err := f.Collector(f.TargetWith("x", map[string]any{"cluster": "x", "links_max_per_subject": -1})); err == nil {
		t.Error("a negative cap accepted")
	}
}

// TestNetworkPolicyTargets: a whole namespace is all its instances, those
// known only from Argo CD included, and an application does not rely on
// itself.
func TestNetworkPolicyTargets(t *testing.T) {
	shop := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "data", Name: "mirror", UID: "mirror",
		Labels: map[string]string{"app.kubernetes.io/part-of": "shop"}}}
	got := links(t, collectLinks(t, egressOptions, FakeKubernetesVersion(Links131, shop)))
	if got[fromWeb+" app/shop"] != nil || got[fromDebug+" app/shop"] == nil {
		t.Errorf("self link, or none from another subject")
	}

	// The Application orion-ci deploys into tekton-orion, where no workload
	// is labelled.
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "tekton-orion"}}
	runner := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "argocd", Name: "runner", UID: "runner"}}
	f := FakeKubernetesVersion(Build131, namespace, runner, egressPolicy("argocd", "out", named("tekton-orion")))
	b := collectOne(t, f, withOptions(t, argoOptions(map[string]any{"links_network_policies": true})))
	if links(t, b)["workload/argocd/deployment/runner app/orion"] == nil {
		t.Errorf("no link to an instance known from Argo CD: %v", summary(t, b))
	}
}
