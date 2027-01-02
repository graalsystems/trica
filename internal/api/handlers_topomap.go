package api

import (
	"context"
	"errors"
	"time"

	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/live"
	"github.com/graalsystems/trica/internal/topomap"
)

// mapMaxStale bounds how far behind the last commit a map may be when the
// shared graph was invalidated and not yet reloaded (ADR 0051).
// default of Config.MapMaxStale.
const mapMaxStale = 10 * time.Second

// pollTimeout bounds a graph reload started by a request.
const pollTimeout = 30 * time.Second

// mapSnapshot is the inventory graph the map is computed from: the shared
// cache when wired, else one loaded for the request.
func (s *Server) mapSnapshot(c *call) (*graph.Snapshot, error) {
	if s.graph != nil {
		if s.graphPolled {
			s.pollGraph(c)
		}
		return s.graph.Recent(c.ctx(), s.mapStale)
	}
	objs, err := s.st.PresentObjects(c.ctx())
	if err != nil {
		return nil, err
	}
	rels, err := s.st.PresentRelations(c.ctx())
	if err != nil {
		return nil, err
	}
	return graph.Build(objs, rels, s.eng.Schema()), nil
}

// pollGraph reloads the shared graph when it was last loaded by a poll more than mapStale ago:
// with nothing to tell it a commit happened, a request is the only thing that can. A failure
// leaves the snapshot in place; Recent reports it when there is none.
func (s *Server) pollGraph(c *call) {
	s.pollMu.Lock()
	due := s.now().Sub(s.lastPoll) >= s.mapStale
	if due {
		s.lastPoll = s.now()
	}
	s.pollMu.Unlock()
	if !due {
		return
	}
	// The reload outlives the request that triggered it: that client leaving must not fail it
	// for everybody else. Only the request that found the poll due gets here, so one reload
	// runs at a time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx()), pollTimeout)
	defer cancel()
	s.graph.Invalidate()
	if _, err := s.graph.Refresh(ctx); err != nil {
		s.log.Error("api: graph reload", "error", err.Error())
		// Not loaded: the next request tries again instead of waiting out mapStale.
		s.pollMu.Lock()
		s.lastPoll = time.Time{}
		s.pollMu.Unlock()
	}
}

// hTopologyMap serves one level of the topology map.
func (s *Server) hTopologyMap(c *call) error {
	q := c.r.URL.Query()
	level, id := q.Get("level"), q.Get("id")
	if level == "" {
		return badRequest("level is required (global, site, room, rack or unplaced)")
	}
	if id != "" {
		var err error
		if id, err = parseUUID(id, "id"); err != nil {
			return err
		}
	}
	snap, err := s.mapSnapshot(c)
	if err != nil {
		return err
	}
	opt := topomap.Options{Allow: func(t, site string) bool {
		return s.auth.Allow(c.p, ActionRead, t, site)
	}}
	var ls *live.Snapshot
	if s.live != nil {
		ls = s.live.Snapshot(c.ctx())
		opt.Live = ls.Links
	}
	m, err := topomap.IndexOf(snap).View(level, id, opt)
	switch {
	case errors.Is(err, topomap.ErrLevel), errors.Is(err, topomap.ErrMismatch):
		return badRequest("%s", err.Error())
	case errors.Is(err, topomap.ErrNotFound):
		return notFound("no such place on the map")
	case errors.Is(err, topomap.ErrForbidden):
		return forbidden("the place is not readable")
	case err != nil:
		return err
	}
	if ls != nil {
		m.Live = topomap.MapLive{Enabled: true, GeneratedAt: ls.GeneratedAt, Stale: ls.Stale, RefreshSeconds: int(ls.Refresh / time.Second)}
	}
	return c.json(200, m)
}
