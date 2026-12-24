package kubernetes

import (
	"reflect"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/pkg/sdk"
)

// storageObjects are synthesised: no claim was recorded.
func storageObjects() []runtime.Object {
	meta := func(ns, name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: ns, Name: name, UID: types.UID(ns + "-" + name)}
	}
	class := func(name, provisioner string) runtime.Object {
		return &storagev1.StorageClass{ObjectMeta: meta("", name), Provisioner: provisioner}
	}
	claim := func(ns, name, class string) runtime.Object {
		c := &corev1.PersistentVolumeClaim{ObjectMeta: meta(ns, name)}
		if class != "" {
			c.Spec.StorageClassName = &class
		}
		return c
	}
	mount := func(claim string) corev1.Volume {
		return corev1.Volume{Name: claim, VolumeSource: corev1.VolumeSource{
			PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim}}}
	}
	deployment := func(ns, name string, labels map[string]string, claims ...string) runtime.Object {
		d := &appsv1.Deployment{ObjectMeta: meta(ns, name)}
		d.Labels = labels
		for _, c := range claims {
			d.Spec.Template.Spec.Volumes = append(d.Spec.Template.Spec.Volumes, mount(c))
		}
		return d
	}
	shop := map[string]string{labelPartOf: "shop", labelComponent: "web"}
	sts := &appsv1.StatefulSet{ObjectMeta: meta("shop", "db")}
	sts.Labels = map[string]string{labelPartOf: "shop", labelComponent: "db"}
	sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}}
	return []runtime.Object{
		class("fast", "rbd.csi.example.com"), class("shared", "fs.csi.example.com"), class("other", "other.example.com"),
		deployment("shop", "web", shop, "uploads", "cache", "static", "gone"), sts,
		claim("shop", "uploads", "shared"), claim("shop", "cache", "fast"),
		claim("shop", "static", ""), claim("shop", "gone", "deleted"),
		// The claims of a StatefulSet scaled to zero, and a claim that only
		// looks like one.
		claim("shop", "data-db-0", "fast"), claim("shop", "data-db-old", "shared"),
		// A workload of no application, in a namespace named like the
		// application it relies on; and the driver's own volume.
		deployment("block-storage", "tool", nil, "scratch"), claim("block-storage", "scratch", "fast"),
		deployment("csi", "provisioner", map[string]string{labelPartOf: "block-storage"}, "state"), claim("csi", "state", "fast"),
		deployment("shop", "unlisted", nil, "u"), claim("shop", "u", "other"),
	}
}

var storageOption = map[string]string{
	"rbd.csi.example.com": "Block Storage",
	"fs.csi.example.com":  "files",
	"deleted":             "files",
}

func collectStorage(t *testing.T, option map[string]string, mutate ...func(*Fake)) (*Fake, *sdk.Batch) {
	t.Helper()
	f := FakeKubernetesVersion(Dev131, storageObjects()...)
	for _, m := range mutate {
		m(f)
	}
	o := map[string]any{"cluster": "dev"}
	if option != nil {
		o["links_storage"] = option
	}
	c, err := f.Collector(f.TargetWith("dev", o))
	if err != nil {
		t.Fatal(err)
	}
	return f, collecttest.Run(t, c)[0]
}

// TestStorageLinks: a claim leads through its class and provisioner to the
// application that serves it, one link per pair.
func TestStorageLinks(t *testing.T) {
	f, b := collectStorage(t, storageOption)
	got := links(t, b)
	want := map[string][]string{
		"instance/shop/web/dev/shop app/files":                     {"StorageClass deleted", "StorageClass shared (fs.csi.example.com)"},
		"instance/shop/web/dev/shop app/block-storage":             {"StorageClass fast (rbd.csi.example.com)"},
		"instance/shop/db/dev/shop app/block-storage":              {"StorageClass fast (rbd.csi.example.com)"},
		"workload/block-storage/deployment/tool app/block-storage": {"StorageClass fast (rbd.csi.example.com)"},
	}
	for k, reasons := range want {
		r := got[k]
		if r == nil {
			t.Errorf("no link %s", k)
			continue
		}
		attrs := map[string]any{"evidence": []string{"storage"}, "reasons": reasons, "level": "high"}
		if r.Confidence != sdk.Deduced || !reflect.DeepEqual(r.Attributes, attrs) {
			t.Errorf("%s: %s %v, want deduced %v", k, r.Confidence, r.Attributes, attrs)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d links %v, want %d", len(got), sortedMapKeys(got), len(want))
	}
	if err := f.ReadOnly(); err != nil {
		t.Error(err)
	}
}

// TestStorageClassName: a class name wins over its provisioner.
func TestStorageClassName(t *testing.T) {
	_, b := collectStorage(t, map[string]string{"rbd.csi.example.com": "block-storage", "fast": "nvme"})
	got := links(t, b)
	if got["instance/shop/db/dev/shop app/nvme"] == nil || got["instance/shop/db/dev/shop app/block-storage"] != nil {
		t.Errorf("links %v", sortedMapKeys(got))
	}
}

// TestStorageOffByDefault: without the option nothing is listed and nothing
// linked; a refused list makes the run partial.
func TestStorageOffByDefault(t *testing.T) {
	f, b := collectStorage(t, nil)
	if n := len(links(t, b)); n != 0 {
		t.Errorf("%d links without the option", n)
	}
	for _, r := range f.Requests() {
		if r.Resource == "persistentvolumeclaims" || r.Resource == "storageclasses" {
			t.Errorf("%s %s without the option", r.Verb, r.Resource)
		}
	}
	for _, resource := range []string{"persistentvolumeclaims", "storageclasses"} {
		_, b := collectStorage(t, storageOption, func(f *Fake) { f.Forbid(resource) })
		if b.Scope != sdk.ScopePartial || b.Health.OK {
			t.Errorf("%s refused: scope %s, health %+v", resource, b.Scope, b.Health)
		}
	}
}

func TestStorageOptionRefused(t *testing.T) {
	f := FakeKubernetes()
	for name, o := range map[string]map[string]string{
		"no application": {"fast": " "},
		"no class":       {" ": "files"},
		"pattern":        {"*.example.com": "files"},
		"twice":          {"fast": "files", " fast": "block"}, //nolint:gocritic // on purpose
	} {
		if _, err := f.Collector(f.TargetWith("x", map[string]any{"cluster": "x", "links_storage": o})); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func sortedMapKeys(m map[string]*sdk.Relation) []string {
	out := keys(m)
	slices.Sort(out)
	return out
}
