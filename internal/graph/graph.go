// Package graph holds the current inventory graph in memory and answers the
// questions that walk it: neighbourhoods, paths and impact (ADR 0011). Past
// states are read from SQL by the store; this package only knows "now".
//
// A Snapshot is immutable. The Cache swaps in a new one after the
// reconciliation engine commits, so readers never see a half-applied batch.
package graph

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/store"
)

// Node is one object of the current graph.
type Node struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	ParentID string         `json:"parent_id,omitempty"`
	Display  string         `json:"display"`
	Status   string         `json:"status"`
	Attrs    map[string]any `json:"attributes,omitempty"`
}

// Edge is one current relation.
type Edge struct {
	Type   string `json:"type"`
	From   string `json:"from"`
	To     string `json:"to"`
	Impact string `json:"impact,omitempty"`
	// Confidence and Attrs are read by the topology map (ADR 0051); they are
	// not part of what MCP serves.
	Confidence string         `json:"-"`
	Attrs      map[string]any `json:"-"`
	// Source is the source of the current row, read by the application map.
	Source string `json:"-"`
}

// Snapshot is an immutable view of the current graph.
type Snapshot struct {
	Nodes    map[string]*Node
	Out      map[string][]Edge
	In       map[string][]Edge
	Children map[string][]string
	Built    time.Time
}

// Node returns the node with id, or nil.
func (s *Snapshot) Node(id string) *Node { return s.Nodes[id] }

// Build assembles a snapshot. Edges whose ends are unknown are dropped (an
// absent object's relations stay in the store, not in the live graph).
func Build(objects []*store.Object, relations []store.Relation, reg *schema.Registry) *Snapshot {
	s := &Snapshot{
		Nodes:    make(map[string]*Node, len(objects)),
		Out:      map[string][]Edge{},
		In:       map[string][]Edge{},
		Children: map[string][]string{},
		Built:    time.Now(),
	}
	for _, o := range objects {
		n := &Node{ID: o.ID, Type: o.Type, Display: o.Display, Status: o.Status, Attrs: o.Attrs}
		if o.ParentID != nil {
			n.ParentID = *o.ParentID
		}
		s.Nodes[o.ID] = n
	}
	for _, n := range s.Nodes {
		if n.ParentID != "" {
			if _, ok := s.Nodes[n.ParentID]; ok {
				s.Children[n.ParentID] = append(s.Children[n.ParentID], n.ID)
			}
		}
	}
	for _, c := range s.Children {
		sort.Strings(c)
	}
	for _, r := range relations {
		if s.Nodes[r.FromID] == nil || s.Nodes[r.ToID] == nil {
			continue
		}
		e := Edge{Type: r.Type, From: r.FromID, To: r.ToID, Confidence: r.Confidence, Attrs: r.Attrs, Source: r.Source}
		if reg != nil {
			if rt, err := reg.Relation(r.Type); err == nil {
				e.Impact = rt.Impact
			}
		}
		s.Out[r.FromID] = append(s.Out[r.FromID], e)
		s.In[r.ToID] = append(s.In[r.ToID], e)
	}
	return s
}

// Loader reads the objects that exist (not absent) and the current relations
// between them: the snapshot holds what exists (ADR 0011, amendment of
// 2026-12-08).
type Loader interface {
	PresentObjects(ctx context.Context) ([]*store.Object, error)
	PresentRelations(ctx context.Context) ([]store.Relation, error)
}

// Cache keeps the latest snapshot and rebuilds it when told the inventory
// changed. Rebuilds are coalesced: many commits in a burst cost one reload.
type Cache struct {
	loader Loader
	schema func() *schema.Registry

	cur   atomic.Pointer[Snapshot]
	dirty atomic.Bool
	// dirtySince is when the snapshot was first marked stale (unix
	// nanoseconds), 0 while it is not.
	dirtySince atomic.Int64
	mu         sync.Mutex // serialises reloads
	now        func() time.Time
}

// NewCache returns an empty cache; call Refresh or Get to load it.
func NewCache(l Loader, reg func() *schema.Registry) *Cache {
	c := &Cache{loader: l, schema: reg, now: time.Now}
	c.dirty.Store(true)
	return c
}

// Invalidate marks the snapshot stale. It is cheap and safe to call from the
// engine's OnCommit hook.
func (c *Cache) Invalidate() {
	if c.dirty.CompareAndSwap(false, true) {
		c.dirtySince.Store(c.now().UnixNano())
	}
}

// Recent returns the current snapshot, or one at most maxStale old since the
// inventory changed: a reader that does not need the last commit (the
// topology map) shares one reload among a burst of commits instead of
// triggering one each.
func (c *Cache) Recent(ctx context.Context, maxStale time.Duration) (*Snapshot, error) {
	if s := c.cur.Load(); s != nil {
		if !c.dirty.Load() {
			return s, nil
		}
		if since := c.dirtySince.Load(); since != 0 && c.now().Sub(time.Unix(0, since)) < maxStale {
			return s, nil
		}
	}
	return c.Refresh(ctx)
}

// Get returns a current snapshot, reloading it first if it is stale.
func (c *Cache) Get(ctx context.Context) (*Snapshot, error) {
	if !c.dirty.Load() {
		if s := c.cur.Load(); s != nil {
			return s, nil
		}
	}
	return c.Refresh(ctx)
}

// Refresh reloads the snapshot unconditionally (unless a concurrent caller
// just did it).
func (c *Cache) Refresh(ctx context.Context) (*Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty.Load() {
		if s := c.cur.Load(); s != nil {
			return s, nil
		}
	}
	// Clear first: a commit landing during the load marks it dirty again.
	c.dirty.Store(false)
	c.dirtySince.Store(0)
	objs, err := c.loader.PresentObjects(ctx)
	if err != nil {
		c.Invalidate()
		return nil, err
	}
	rels, err := c.loader.PresentRelations(ctx)
	if err != nil {
		c.Invalidate()
		return nil, err
	}
	var reg *schema.Registry
	if c.schema != nil {
		reg = c.schema()
	}
	s := Build(objs, rels, reg)
	c.cur.Store(s)
	return s, nil
}
