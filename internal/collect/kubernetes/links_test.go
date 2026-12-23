package kubernetes

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/graalsystems/trica/pkg/sdk"
)

// The kinds the recorded and synthesised Applications deploy, and who serves
// them.
var resourceLinks = map[string]string{
	"InfisicalSecret.secrets.infisical.com": "vault",
	"Certificate.cert-manager.io":           "certs",
	"CiliumNetworkPolicy.cilium.io":         "cni",
	"StorageClass.storage.k8s.io":           "storage",
}

// links indexes the relies_on relations of a batch by "from to".
func links(t *testing.T, b *sdk.Batch) map[string]*sdk.Relation {
	t.Helper()
	out := map[string]*sdk.Relation{}
	for _, r := range b.Relations {
		if r.Type != linkType {
			continue
		}
		k := r.From.Ref + " " + r.To.Ref
		if out[k] != nil {
			t.Errorf("two relies_on relations for %s", k)
		}
		out[k] = r
	}
	return out
}

func wantLink(t *testing.T, got map[string]*sdk.Relation, instance, app string, evidence []string, reasons ...string) {
	t.Helper()
	r := got["instance/"+instance+" app/"+app]
	if r == nil {
		t.Errorf("%s does not rely on %s", instance, app)
		return
	}
	want := map[string]any{"evidence": evidence, "reasons": reasons, "level": "high"}
	if r.Confidence != sdk.Deduced || !reflect.DeepEqual(r.Attributes, want) {
		t.Errorf("%s -> %s: %s %v, want deduced %v", instance, app, r.Confidence, r.Attributes, want)
	}
}

// linkedTo lists what relies on app, as instance keys.
func linkedTo(got map[string]*sdk.Relation, app string) []string {
	var out []string
	for _, r := range got {
		if r.To.Ref == "app/"+app {
			out = append(out, strings.TrimPrefix(r.From.Ref, "instance/"))
		}
	}
	sort.Strings(out)
	return out
}

// TestArgoLinks: every instance Argo CD deploys relies on the application
// Argo CD is; what provisions a tenant speaks of the tenant's instances.
func TestArgoLinks(t *testing.T) {
	_, b := collectBuild(t, map[string]any{"links_argocd": "Argo CD"})
	got := links(t, b)

	o := object(t, b, "app/argo-cd")
	if o.Type != "application" || o.Identity["name"] != "argo-cd" {
		t.Errorf("the target application: %+v", o)
	}
	wantLink(t, got, "orion/ci/build/tekton-orion", "argo-cd", []string{"argocd_application"}, "Argo CD Application orion-ci")
	// The platform's own Application in a platform project keeps its link.
	wantLink(t, got, "platform/coredns/build/kube-system", "argo-cd", []string{"argocd_application"}, "Argo CD Application coredns-build")
	// orion-tenant-base-dev is the platform's, and deploys into orion.
	wantLink(t, got, "orion/app/dev/orion", "argo-cd", []string{"argocd_application"},
		"Argo CD Application orion-app-dev", "Argo CD Application orion-tenant-base-dev")
	if n := len(linkedTo(got, "argo-cd")); n == 0 || got["instance/platform/tenant-base/dev/orion app/argo-cd"] != nil {
		t.Errorf("%d links; the tenant's provisioning is still said of the platform", n)
	}
}

// TestArgoResourceLinks: a kind an Application deploys is a link to whoever
// serves it, one relation per pair, about the tenant for what the platform
// deploys into its namespace.
func TestArgoResourceLinks(t *testing.T) {
	_, b := collectBuild(t, map[string]any{"links_argocd_resources": resourceLinks})
	got := links(t, b)
	evidence := []string{"argocd_resource"}
	by := " in Argo CD Application "

	// Two InfisicalSecrets are one reason.
	wantLink(t, got, "nova-suite/worker/build/nova-staging", "vault", evidence,
		"InfisicalSecret.secrets.infisical.com"+by+"nova-worker-staging")
	wantLink(t, got, "nova-suite/worker/build/nova-staging", "certs", evidence,
		"Certificate.cert-manager.io"+by+"nova-worker-staging")

	// Every instance of orion in the namespace orion of dev, and nothing
	// of the platform, of prod or of another tenant.
	var orion []string
	for _, k := range instanceKeys(b) {
		if strings.HasPrefix(k, "orion/") && strings.HasSuffix(k, "/dev/orion") {
			orion = append(orion, k)
		}
	}
	if len(orion) < 2 {
		t.Fatalf("instances of orion on dev: %v", orion)
	}
	for _, app := range []string{"cni", "storage"} { // the storage class is cluster-scoped
		if who := linkedTo(got, app); !slices.Equal(who, orion) {
			t.Errorf("%s: %v rely on it, want %v", app, who, orion)
		}
	}
	for _, k := range orion {
		wantLink(t, got, k, "vault", evidence, "InfisicalSecret.secrets.infisical.com"+by+"orion-tenant-base-dev")
	}
}

// TestArgoLinksMerge: what the two options find for one pair is one relation,
// with the union of the evidence and of the reasons, sorted; a link of an
// application to itself is dropped.
func TestArgoLinksMerge(t *testing.T) {
	_, b := collectBuild(t, map[string]any{
		"links_argocd": "gitops",
		"links_argocd_resources": map[string]string{
			"InfisicalSecret.secrets.infisical.com": "gitops",
			"Certificate.cert-manager.io":           "gitops",
			"CiliumNetworkPolicy.cilium.io":         "nova-suite", // nova-suite deploys none
		},
	})
	got := links(t, b)
	by := " in Argo CD Application nova-worker-staging"
	wantLink(t, got, "nova-suite/worker/build/nova-staging", "gitops", []string{"argocd_application", "argocd_resource"},
		"Argo CD Application nova-worker-staging", "Certificate.cert-manager.io"+by, "InfisicalSecret.secrets.infisical.com"+by)

	_, self := collectBuild(t, map[string]any{"links_argocd": "nova-suite"})
	got = links(t, self)
	if len(got) == 0 || got["instance/nova-suite/worker/build/nova-staging app/nova-suite"] != nil {
		t.Errorf("%d links, one of an application to itself", len(got))
	}
}

// TestLinkSubjects: whose evidence it is.
func TestLinkSubjects(t *testing.T) {
	x := &builder{
		cfg:   &config{environment: "build", platformNS: map[string]bool{"kube-system": true}},
		nsEnv: map[string]string{"eu": "prod-eu"},
		instances: map[string]bool{
			"instance/platform/base/dev/shared":  true,
			"instance/orion/api/dev/shared":      true,
			"instance/lyra/api/dev/shared":       true,
			"instance/orion/api/prod/shared":     true,
			"instance/platform/base/dev/empty":   true,
			"instance/cni/agent/dev/kube-system": true,
			"instance/orion/web/prod-eu/eu":      true,
		},
	}
	residents := x.residents()
	own := "instance/platform/base/dev/x"
	platform := argoPlacement{platform: true, environment: "dev"}
	local := argoPlacement{platform: true, environment: "build"}
	for _, tc := range []struct {
		name, namespace string
		pl              argoPlacement
		server          string
		want            []string
	}{
		{"several applications: all, not the platform's", "shared", platform, devServer,
			[]string{"instance/lyra/api/dev/shared", "instance/orion/api/dev/shared"}},
		{"no application: its own", "empty", platform, devServer, []string{own}},
		{"a namespace of the platform: its own", "kube-system", platform, devServer, []string{own}},
		{"no namespace: its own", "", platform, devServer, []string{own}},
		{"not filed under the platform: its own", "shared", argoPlacement{app: "vault", environment: "dev"}, devServer, []string{own}},
		{"a labelled namespace of this cluster", "eu", local, inClusterServer, []string{"instance/orion/web/prod-eu/eu"}},
		{"the label of this cluster says nothing of another", "eu", local, devServer, []string{own}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := argoEntry{app: &argoApp{destServer: tc.server}, pl: tc.pl, instance: own}
			if got := x.subjects(e, tc.namespace, residents); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLinksOptIn: no link without an option, and no new read with one.
func TestLinksOptIn(t *testing.T) {
	with, on := collectBuild(t, map[string]any{"links_argocd": "argo-cd", "links_argocd_resources": resourceLinks})
	without, off := collectBuild(t, nil)
	if len(links(t, on)) == 0 {
		t.Fatal("no link with the options set")
	}
	if n := count(off, "application"); n == 0 || len(links(t, off)) != 0 {
		t.Errorf("%d links with no option set", len(links(t, off)))
	}
	if a, b := with.Requests(), without.Requests(); !reflect.DeepEqual(a, b) {
		t.Errorf("requests with the options %v, without %v", a, b)
	}
}

// TestLinksAreStable: the same cluster gives the same attributes, byte for
// byte, so that an unchanged link writes no history.
func TestLinksAreStable(t *testing.T) {
	extra := map[string]any{"links_argocd": "argo-cd", "links_argocd_resources": resourceLinks}
	var first []byte
	for i := range 5 {
		_, b := collectBuild(t, extra)
		var rels []*sdk.Relation
		for _, r := range b.Relations {
			if r.Type == linkType {
				rels = append(rels, r)
			}
		}
		raw, err := json.Marshal(rels)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case len(rels) == 0:
			t.Fatal("no link")
		case i == 0:
			first = raw
		case string(raw) != string(first):
			t.Fatal("two runs on the same cluster give different links")
		}
	}
}

func TestResourceKey(t *testing.T) {
	for _, tc := range []struct{ group, kind, want string }{
		{"", "Secret", "Secret"},
		{"cert-manager.io", "Certificate", "Certificate.cert-manager.io"},
		{"storage.k8s.io", "StorageClass", "StorageClass.storage.k8s.io"},
	} {
		if got := resourceKey(tc.group, tc.kind); got != tc.want {
			t.Errorf("resourceKey(%q, %q) = %q, want %q", tc.group, tc.kind, got, tc.want)
		}
	}
}

// TestRegistryLinks: an instance relies on whoever serves the registry of the
// images it runs.
func TestRegistryLinks(t *testing.T) {
	registries := map[string]any{"cluster": "dev", "links_registries": map[string]string{"Registry.Example.Test": "registry"}}
	b := collectOne(t, FakeKubernetesVersion(Dev131), withOptions(t, registries))
	got := links(t, b)
	keys := instanceKeys(b)
	if len(keys) == 0 || !slices.Equal(linkedTo(got, "registry"), keys) {
		t.Errorf("%v rely on the registry, want every instance %v", linkedTo(got, "registry"), keys)
	}
	for _, k := range keys {
		wantLink(t, got, k, "registry", []string{"registry"}, "image from registry.example.test")
	}
	if o := object(t, b, "app/registry"); o.Identity["name"] != "registry" {
		t.Errorf("the target application: %+v", o)
	}

	// The recorded build cluster: images that name no registry are Docker
	// Hub's, and an application does not rely on itself.
	_, b = collectBuild(t, map[string]any{"links_registries": map[string]string{"docker.io": "hub"}})
	wantLink(t, links(t, b), "platform/harbor/build/harbor", "hub", []string{"registry"}, "image from docker.io")
	_, b = collectBuild(t, map[string]any{
		"platform_applications": map[string]string{"harbor": "harbor"},
		"links_registries":      map[string]string{"docker.io": "harbor", "quay.io": "quay"},
	})
	got = links(t, b)
	if len(linkedTo(got, "quay")) == 0 {
		t.Fatal("no link to compare with")
	}
	for _, k := range linkedTo(got, "harbor") {
		if strings.HasPrefix(k, "harbor/") {
			t.Errorf("%s relies on its own application", k)
		}
	}

	// No option, no link.
	b = collectOne(t, FakeKubernetesVersion(Dev131), withOptions(t, map[string]any{"cluster": "dev"}))
	if len(links(t, b)) != 0 || len(instanceKeys(b)) == 0 {
		t.Errorf("%d links with no option set", len(links(t, b)))
	}
}

// TestRegistryLinksSubjects: images of two hosts of one application are one
// link with both reasons; a workload of no application, and a job, have none.
func TestRegistryLinksSubjects(t *testing.T) {
	deployment := func(name string, labels map[string]string, images ...string) *appsv1.Deployment {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", UID: types.UID("uid-" + name), Labels: labels}}
		for _, img := range images {
			d.Spec.Template.Spec.Containers = append(d.Spec.Template.Spec.Containers, corev1.Container{Name: "c", Image: img})
		}
		return d
	}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "once", Namespace: "shop", UID: "uid-once", Labels: map[string]string{labelPartOf: "till"}},
		Spec: batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "a.example.test/once:1"}}}}}}
	f := FakeKubernetes(job,
		deployment("front", map[string]string{labelPartOf: "shop", labelComponent: "front"},
			"b.example.test/front:1", "a.example.test/sidecar:1", "a.example.test/agent:1"),
		deployment("stray", nil, "a.example.test/stray:1"))
	b := collectOne(t, f, withOptions(t, map[string]any{"cluster": "lab-cluster",
		"links_registries": map[string]string{"a.example.test": "registry", "b.example.test": "registry"}}))
	got := links(t, b)
	wantLink(t, got, "shop/front/lab-cluster/shop", "registry", []string{"registry"},
		"image from a.example.test", "image from b.example.test")
	if len(got) != 1 {
		t.Errorf("%d links, want the one of the filed workload", len(got))
	}
}

func TestImageRegistry(t *testing.T) {
	for ref, want := range map[string]string{
		"nginx":                            "docker.io",
		"nginx:1.27":                       "docker.io",
		"library/nginx":                    "docker.io",
		"docker.io/nginx":                  "docker.io",
		"registry.example.test/team/app:2": "registry.example.test",
		"Registry.Example.Test/team/app":   "registry.example.test",
		"registry.example.test:5000/app@sha256:abc": "registry.example.test:5000",
		"localhost/app":          "localhost",
		"localhost:5000/app:dev": "localhost:5000",
		"team/app@sha256:abc":    "docker.io",
	} {
		if got := imageRegistry(ref); got != want {
			t.Errorf("imageRegistry(%q) = %q, want %q", ref, got, want)
		}
	}
}
