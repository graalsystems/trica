package kubernetes_test

import (
	"context"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect/collecttest"
	"github.com/graalsystems/trica/internal/collect/kubernetes"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/testdb"
)

// TestEgressLinksThroughTheEngine: the links of the egress rules are stored,
// and a second identical run changes nothing.
func TestEgressLinksThroughTheEngine(t *testing.T) {
	reg := schema.Builtin()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	engine := &reconcile.Engine{Store: testdb.New(t), Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return now }}
	run := func() (links int, res *reconcile.Result) {
		f := kubernetes.FakeKubernetesVersion(kubernetes.Links131)
		c, err := f.Collector(f.TargetWith("dev", map[string]any{
			"cluster": "dev", "links_network_policies": true, "links_cilium": true,
			"links_hosts": map[string]string{"mail.example.test": "payments", "192.0.2.0/23": "office",
				"203.0.113.0/24": "partner", "*.objects.example.test": "object-storage"},
		}))
		if err != nil {
			t.Fatal(err)
		}
		b := collecttest.Run(t, c)[0]
		for _, r := range b.Relations {
			if r.Type == "relies_on" {
				links++
			}
		}
		if res, err = engine.Apply(context.Background(), b, "", ""); err != nil {
			t.Fatal(err)
		}
		return links, res
	}
	n, first := run()
	if n != 11 || first.RelationsOpened < n || len(first.Warnings) != 0 {
		t.Fatalf("%d links, %d relations opened, %v", n, first.RelationsOpened, first.Warnings)
	}
	_, again := run()
	if again.Created != 0 || again.ValuesChanged != 0 || again.RelationsOpened != 0 || again.RelationsClosed != 0 || len(again.Changes) != 0 {
		t.Errorf("an unchanged cluster: %+v", again)
	}
}
