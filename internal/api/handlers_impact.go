package api

import (
	"cmp"
	"slices"
	"strings"

	"github.com/graalsystems/trica/internal/graph"
)

// maxImpactObjects bounds the failed objects, and the anchors, of one query.
const maxImpactObjects = 50

// ImpactView is what fails when some objects fail, as far as the caller may
// read it: the counts first, then a page of the affected objects.
type ImpactView struct {
	Failed         []ObjectRef    `json:"failed"`
	Affected       int            `json:"affected"`
	Down           int            `json:"down"`
	Degraded       int            `json:"degraded"`
	DownByType     map[string]int `json:"down_by_type"`
	DegradedByType map[string]int `json:"degraded_by_type"`
	// Total counts the affected objects listed: those of the types asked for.
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
	Items  []graph.Affected `json:"items"`
}

// csv reads a comma separated query parameter, without blanks or repeats.
func (c *call) csv(name string) []string {
	var out []string
	for _, v := range strings.Split(c.r.URL.Query().Get(name), ",") {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (c *call) impactIDs(name string) ([]string, error) {
	ids := c.csv(name)
	if len(ids) > maxImpactObjects {
		return nil, badRequest("%s lists at most %d objects", name, maxImpactObjects)
	}
	for i := range ids {
		var err error
		if ids[i], err = parseUUID(ids[i], name); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// hImpact serves what goes down or degrades if objects fail (ADR 0011).
func (s *Server) hImpact(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	failed, err := c.impactIDs("objects")
	if err != nil {
		return err
	}
	if len(failed) == 0 {
		return badRequest("objects is required: between 1 and %d object ids, comma separated", maxImpactObjects)
	}
	anchors, err := c.impactIDs("anchors")
	if err != nil {
		return err
	}
	types := c.csv("types")
	for _, t := range types {
		if _, ok := s.registry().Types[t]; !ok {
			return badRequest("%q is not an object type of the registry", t)
		}
	}

	snap, err := s.mapSnapshot(c)
	if err != nil {
		return err
	}
	// Failed objects and anchors are read by the caller, or are as unknown: an
	// anchor nobody lets them read would tell what it is connected to.
	named := append(append([]string(nil), failed...), anchors...)
	objs, _, err := c.visibleObjects(named)
	if err != nil {
		return err
	}
	for _, id := range named {
		if objs[id] == nil {
			return notFound("no object %s", id)
		}
		if n := snap.Node(id); n == nil || n.Status == graph.StatusAbsent {
			return notFound("no object %s in the dependency graph: it is absent, or too recent", id)
		}
	}
	res, err := snap.Impact(failed, graph.ImpactOptions{Anchors: anchors})
	if err != nil {
		return err
	}

	// The graph knows every object; the caller reads some of them only.
	ids := make([]string, 0, 2*len(res.Affected))
	for _, a := range res.Affected {
		ids = append(ids, a.ID)
		if a.Cause != "" {
			ids = append(ids, a.Cause)
		}
	}
	visible, _, err := c.visibleObjects(ids)
	if err != nil {
		return err
	}
	view := ImpactView{Failed: []ObjectRef{}, DownByType: map[string]int{}, DegradedByType: map[string]int{}}
	for _, id := range res.Failed {
		o := objs[id]
		view.Failed = append(view.Failed, ObjectRef{ID: o.ID, Type: o.Type, Display: o.Display})
	}
	items := []graph.Affected{}
	for _, a := range res.Affected {
		if visible[a.ID] == nil {
			continue
		}
		if visible[a.Cause] == nil && objs[a.Cause] == nil {
			a.Cause = ""
		}
		view.Affected++
		if a.State == graph.StateDown {
			view.Down++
			view.DownByType[a.Type]++
		} else {
			view.Degraded++
			view.DegradedByType[a.Type]++
		}
		if len(types) == 0 || slices.Contains(types, a.Type) {
			items = append(items, a)
		}
	}
	slices.SortFunc(items, func(a, b graph.Affected) int {
		down := func(x graph.Affected) int {
			if x.State == graph.StateDown {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(down(a), down(b)), cmp.Compare(a.Depth, b.Depth), strings.Compare(a.Display, b.Display), strings.Compare(a.ID, b.ID))
	})
	page := pageOf(items, pp, false)
	view.Total, view.Limit, view.Offset, view.Items = page.Total, page.Limit, page.Offset, page.Items
	return c.json(200, view)
}
