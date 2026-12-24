package api

import (
	"errors"
	"strconv"

	"github.com/graalsystems/trica/internal/appmap"
)

// hApplicationMap serves the applications and the links between them.
func (s *Server) hApplicationMap(c *call) error {
	q := c.r.URL.Query()
	opt := appmap.Options{Filter: q.Get("filter"), Allow: func(t, site string) bool {
		return s.auth.Allow(c.p, ActionRead, t, site)
	}}
	if id := q.Get("id"); id != "" {
		var err error
		if opt.Focus, err = parseUUID(id, "id"); err != nil {
			return err
		}
	}
	if v := q.Get("evidence"); v != "" {
		evidence, err := strconv.ParseBool(v)
		if err != nil {
			return badRequest("evidence must be true or false")
		}
		opt.DeclaredOnly = !evidence
	}
	snap, err := s.mapSnapshot(c)
	if err != nil {
		return err
	}
	m, err := appmap.IndexOf(snap).Map(opt)
	switch {
	case errors.Is(err, appmap.ErrFilter):
		return badRequest("filter must be %s or %s (%s needs the evidence)", appmap.FilterUndeclared, appmap.FilterUnevidenced, appmap.FilterUndeclared)
	case errors.Is(err, appmap.ErrNotFound):
		return notFound("no application %s on the map", opt.Focus)
	case err != nil:
		return err
	}
	for _, l := range m.Links {
		for i := range l.Members {
			if l.Members[i].Attributes != nil {
				l.Members[i].Attributes = redactMap(l.Members[i].Attributes)
			}
		}
	}
	return c.json(200, m)
}
