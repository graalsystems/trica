// Package appmap computes the application map from the current graph: the
// applications, and the links between them rolled up from the relations of
// their components, instances, workloads and endpoints.
//
// A link is declared (depends_on, calls: it moves impact) or evidence
// (relies_on: it moves none, ADR 0075), or both. Rights are applied to all of
// it: a caller learns nothing, in a list or in a count, from an object or a
// relation it may not read.
package appmap

import (
	"slices"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/place"
	"github.com/graalsystems/trica/internal/schema"
)

// The relation types that link applications.
const (
	relDependsOn = "depends_on"
	relCalls     = "calls"
)

// The object types the map reads.
const (
	typeApplication = "application"
	typeComponent   = "component"
	typeInstance    = "component_instance"
	typeWorkload    = "workload"
	typeEndpoint    = "endpoint"
	typeTeam        = "team"
	typePerson      = "person"
)

// path is one way an end of a relation belongs to an application: the
// objects it goes through, the end first and the application last. A caller
// that may not read one of them does not learn that the end is that
// application's.
type path []string

func (p path) app() string { return p[len(p)-1] }

// rel is one current relation that may link applications.
type rel struct {
	edge     graph.Edge
	from, to []path
}

// Index is what the maps of one snapshot share. It holds no rights: those are
// applied by each Map.
type Index struct {
	Snap *graph.Snapshot

	apps []string
	// instances maps an application to its instances, each as the path from
	// the instance to the application.
	instances map[string][]path
	rels      []rel

	sites sync.Map // id -> string
}

var memo atomic.Pointer[Index]

// IndexOf returns the index of snap, built once for the requests that share a
// snapshot.
func IndexOf(snap *graph.Snapshot) *Index {
	if ix := memo.Load(); ix != nil && ix.Snap == snap {
		return ix
	}
	ix := newIndex(snap)
	memo.Store(ix)
	return ix
}

func newIndex(snap *graph.Snapshot) *Index {
	ix := &Index{Snap: snap, instances: map[string][]path{}}
	ids := make([]string, 0, len(snap.Nodes))
	for id, n := range snap.Nodes {
		if n.Status != graph.StatusAbsent {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		switch ix.typeOf(id) {
		case typeApplication:
			ix.apps = append(ix.apps, id)
		case typeInstance:
			for _, p := range ix.paths(id) {
				ix.instances[p.app()] = append(ix.instances[p.app()], p)
			}
		}
	}
	for _, id := range ids {
		for _, e := range snap.Out[id] {
			if e.Type != relDependsOn && e.Type != relCalls && e.Type != schema.ReliesOn {
				continue
			}
			r := rel{edge: e, from: ix.paths(e.From), to: ix.paths(e.To)}
			// A relation between two things that are no part of the
			// application layer (a device that depends on a device) is not
			// the map's business.
			if len(r.from) == 0 && len(r.to) == 0 && !ix.applicationLayer(e.From) && !ix.applicationLayer(e.To) {
				continue
			}
			ix.rels = append(ix.rels, r)
		}
	}
	return ix
}

func (ix *Index) node(id string) *graph.Node {
	n := ix.Snap.Nodes[id]
	if n == nil || n.Status == graph.StatusAbsent {
		return nil
	}
	return n
}

func (ix *Index) typeOf(id string) string {
	if n := ix.node(id); n != nil {
		return n.Type
	}
	return ""
}

func (ix *Index) applicationLayer(id string) bool {
	switch ix.typeOf(id) {
	case typeApplication, typeComponent, typeInstance, typeWorkload, typeEndpoint:
		return true
	}
	return false
}

// paths lists the ways id belongs to applications: an application is itself;
// a component and an instance go up their parents; a workload is what the
// instances that run on it are; an endpoint is what it exposes.
func (ix *Index) paths(id string) []path {
	n := ix.node(id)
	if n == nil {
		return nil
	}
	switch n.Type {
	case typeApplication:
		return []path{{id}}
	case typeComponent:
		if ix.typeOf(n.ParentID) == typeApplication {
			return []path{{id, n.ParentID}}
		}
	case typeInstance:
		if ix.typeOf(n.ParentID) == typeComponent {
			return through(id, ix.paths(n.ParentID))
		}
	case typeWorkload:
		var out []path
		for _, e := range ix.Snap.In[id] {
			if e.Type == "runs_on" && ix.typeOf(e.From) == typeInstance {
				out = append(out, through(id, ix.paths(e.From))...)
			}
		}
		return out
	case typeEndpoint:
		var out []path
		for _, e := range ix.Snap.In[id] {
			// A service or an ingress in front of it is no endpoint's
			// source here: only what resolves to an application is.
			if e.Type == "exposed_by" && ix.typeOf(e.From) != typeEndpoint {
				out = append(out, through(id, ix.paths(e.From))...)
			}
		}
		return out
	}
	return nil
}

func through(id string, up []path) []path {
	out := make([]path, len(up))
	for i, p := range up {
		out[i] = slices.Concat(path{id}, p)
	}
	return out
}

// site is the site rights see an object in (the rule of the rights query,
// place.Graph, ADR 0058), "" for none or several.
func (ix *Index) site(id string) string {
	if v, ok := ix.sites.Load(id); ok {
		return v.(string)
	}
	site := place.Graph{
		Type: func(id string) string {
			if n := ix.Snap.Nodes[id]; n != nil {
				return n.Type
			}
			return ""
		},
		Parent: func(id string) string {
			if n := ix.Snap.Nodes[id]; n != nil {
				return n.ParentID
			}
			return ""
		},
		Targets: func(id, relType string) []string {
			var out []string
			for _, e := range ix.Snap.Out[id] {
				if e.Type == relType {
					out = append(out, e.To)
				}
			}
			return out
		},
	}.Site(id)
	ix.sites.Store(id, site)
	return site
}
