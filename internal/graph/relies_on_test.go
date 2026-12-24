package graph

import (
	"testing"

	"github.com/graalsystems/trica/internal/schema"
)

// reliesWorld: front's instance relies on tool; back depends on front.
func reliesWorld(t *testing.T) *Snapshot {
	t.Helper()
	// Without this, an unknown relation type also has no impact.
	if _, err := schema.Builtin().Relation(schema.ReliesOn); err != nil {
		t.Fatal(err)
	}
	w := &world{}
	w.add("front", "application", "", nil).add("front/web", "component", "front", nil)
	w.add("front/web/1", "component_instance", "front/web", nil)
	w.add("tool", "application", "", nil).add("tool/srv", "component", "tool", nil)
	w.add("tool/srv/1", "component_instance", "tool/srv", nil)
	w.add("back", "application", "", nil).rel("depends_on", "back", "front")
	w.rel(schema.ReliesOn, "front/web/1", "tool")
	return w.snapshot()
}

func TestReliesOnPropagatesNothing(t *testing.T) {
	s := reliesWorld(t)
	r, err := s.Impact([]string{"tool/srv/1"}, ImpactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The tool is down with its only instance; nothing that relies on it is,
	// nor what depends on that.
	hit := map[string]bool{}
	for _, a := range r.Affected {
		hit[a.ID] = true
	}
	if !hit["tool"] {
		t.Errorf("affected %+v, want the tool", r.Affected)
	}
	for _, id := range []string{"front", "front/web", "front/web/1", "back"} {
		if hit[id] {
			t.Errorf("%s is affected: relies_on moved impact (%+v)", id, r.Affected)
		}
	}
}

func TestShortestPathIgnoresReliesOnByDefault(t *testing.T) {
	s := reliesWorld(t)
	p, err := s.ShortestPath("front/web/1", "tool", nil)
	if err != nil || p != nil {
		t.Errorf("path %v, %v: relies_on must not connect by default", p, err)
	}
	if p, _ = s.ShortestPath("front/web/1", "tool", []string{schema.ReliesOn}); len(p) != 2 {
		t.Errorf("path %v: relies_on named must be followed", p)
	}
	// Only relies_on is left out.
	if p, _ = s.ShortestPath("back", "front/web/1", nil); len(p) != 4 {
		t.Errorf("path %v, want back, front, web, instance", p)
	}
}
