package reconcile_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// An evidence link lives beside a declared dependency between the same two
// objects, keeps its attributes as a set, and refuses an unknown kind.
func TestDeducedLinkLeavesDeclaredDependencyAlone(t *testing.T) {
	e, s, c := newEngine(t, reconcile.Policy{})
	ctx := context.Background()
	apps := func(source string, conf sdk.Confidence) *sdk.Batch {
		b := batch(c, source, sdk.ScopeFull)
		b.Confidence = conf
		b.Object("a", "application").Identify("name", "front")
		b.Object("t", "application").Identify("name", "tool")
		return b
	}
	declared := apps("user:v", sdk.Declared)
	declared.Relate("depends_on", "a", "t")
	r := apply(t, e, declared)

	link := func(evidence ...string) *reconcile.Result {
		b := apps("kubernetes:lab", sdk.Observed)
		rel := b.Relate("relies_on", "a", "t").With("evidence", evidence).
			With("reasons", []string{"b", "a"}).With("level", "high")
		rel.Confidence = sdk.Deduced
		return apply(t, e, b)
	}
	link("registry", "argocd_resource")

	current := func() map[string]struct {
		source, confidence string
		attrs              map[string]any
	} {
		rels, err := s.RelationsOf(ctx, r.Objects["a"], nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]struct {
			source, confidence string
			attrs              map[string]any
		}{}
		for _, rel := range rels {
			v := out[rel.Type]
			v.source, v.confidence, v.attrs = rel.Source, rel.Confidence, rel.Attrs
			out[rel.Type] = v
		}
		return out
	}
	got := current()
	if d := got["depends_on"]; d.source != "user:v" || d.confidence != "declared" {
		t.Errorf("declared dependency %+v, want it untouched", d)
	}
	want := map[string]any{"evidence": []any{"argocd_resource", "registry"}, "reasons": []any{"a", "b"}, "level": "high"}
	if l := got["relies_on"]; l.confidence != "deduced" || !reflect.DeepEqual(l.attrs, want) {
		t.Errorf("relies_on %+v, want deduced with %v", l, want)
	}

	// The same evidence in another order and twice is the same link.
	if again := link("argocd_resource", "registry", "registry"); again.RelationsOpened+again.RelationsClosed != 0 || len(again.Changes) != 0 {
		t.Errorf("an unchanged link was rewritten: %+v", again.Changes)
	}

	// An unknown kind of evidence never reaches the store.
	bad := link("guesswork")
	if len(bad.Warnings) == 0 {
		t.Error("no warning for an unknown kind of evidence")
	}
	if l := current()["relies_on"]; l.attrs["evidence"] != nil {
		t.Errorf("evidence %v stored from an unknown value", l.attrs["evidence"])
	}
}
