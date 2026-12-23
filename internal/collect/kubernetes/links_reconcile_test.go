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

// TestLinksThroughTheEngine: the links of the recorded cluster are stored, and
// a second identical run opens and closes nothing.
func TestLinksThroughTheEngine(t *testing.T) {
	reg := schema.Builtin()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	engine := &reconcile.Engine{Store: testdb.New(t), Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return now }}
	run := func() (links int, res *reconcile.Result) {
		f := kubernetes.FakeKubernetesVersion(kubernetes.Build131)
		c, err := f.Collector(f.TargetWith("build", map[string]any{
			"cluster": "build", "environment": "build", "argocd": true,
			"argocd_clusters":          map[string]string{"https://203.0.113.1:6443": "dev", "https://198.51.100.1:6443": "prod"},
			"argocd_platform_projects": []string{"infra"},
			"links_argocd":             "argo-cd",
			"links_argocd_resources":   map[string]string{"InfisicalSecret.secrets.infisical.com": "vault"},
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
	if n == 0 || first.RelationsOpened < n {
		t.Fatalf("%d links, %d relations opened", n, first.RelationsOpened)
	}
	_, again := run()
	if again.RelationsOpened != 0 || again.RelationsClosed != 0 {
		t.Errorf("an unchanged cluster opened %d and closed %d relations", again.RelationsOpened, again.RelationsClosed)
	}
}
