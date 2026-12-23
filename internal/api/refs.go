package api

import "github.com/graalsystems/trica/internal/store"

// An object names others: its parent, the site it is in. Reading it does not
// give the right to read those, whose ids are then left out; the object itself
// is shown as usual.

// readableIDs returns those of the ids that name an object the caller may
// read. Empty ids are ignored.
func (c *call) readableIDs(ids []string) (map[string]bool, error) {
	seen := map[string]bool{"": true}
	var ask []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			ask = append(ask, id)
		}
	}
	objs, _, err := c.visibleObjects(ask)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(objs))
	for id := range objs {
		out[id] = true
	}
	return out, nil
}

// hideViewRefs clears, on each view, the parent id and the site id the caller
// may not read.
func (c *call) hideViewRefs(views ...*ObjectView) error {
	var ids []string
	for _, v := range views {
		if v.ParentID != nil {
			ids = append(ids, *v.ParentID)
		}
		ids = append(ids, v.SiteID)
	}
	ok, err := c.readableIDs(ids)
	if err != nil {
		return err
	}
	for _, v := range views {
		if v.ParentID != nil && !ok[*v.ParentID] {
			v.ParentID = nil
		}
		if !ok[v.SiteID] {
			v.SiteID = ""
		}
	}
	return nil
}

// hideEndRefs clears, on each end of the relations, the parent id and the site
// id the caller may not read.
func (c *call) hideEndRefs(links []RelationLink) error {
	ends := make([]*RelationEnd, 0, 2*len(links))
	for i := range links {
		ends = append(ends, &links[i].From, &links[i].To)
	}
	var ids []string
	for _, e := range ends {
		ids = append(ids, e.ParentID, e.SiteID)
	}
	ok, err := c.readableIDs(ids)
	if err != nil {
		return err
	}
	for _, e := range ends {
		if !ok[e.ParentID] {
			e.ParentID = ""
		}
		if !ok[e.SiteID] {
			e.SiteID = ""
		}
	}
	return nil
}

// hideParents clears, on objects just read from the store, the parent id the
// caller may not read.
func (c *call) hideParents(objs []*store.Object) error {
	var ids []string
	for _, o := range objs {
		if o.ParentID != nil {
			ids = append(ids, *o.ParentID)
		}
	}
	ok, err := c.readableIDs(ids)
	if err != nil {
		return err
	}
	for _, o := range objs {
		if o.ParentID != nil && !ok[*o.ParentID] {
			o.ParentID = nil
		}
	}
	return nil
}

// parentKey is the system attribute an object's parent is historised under.
const parentKey = "_parent"

// hideIDValues empties those of the values that are the id of an object the
// caller may not read.
func (c *call) hideIDValues(values []*any) error {
	var ids []string
	for _, v := range values {
		id, _ := (*v).(string)
		ids = append(ids, id)
	}
	ok, err := c.readableIDs(ids)
	if err != nil {
		return err
	}
	for i, v := range values {
		if ids[i] != "" && !ok[ids[i]] {
			*v = nil
		}
	}
	return nil
}

// visibleValues strips sensitive attributes from history rows and, in the
// history of the parent, the ids the caller may not read. The rows stay: the
// periods say when the object moved.
func (c *call) visibleValues(in []store.Value) ([]store.Value, error) {
	out := redactValues(in)
	var ids []*any
	for i := range out {
		if out[i].Key == parentKey {
			ids = append(ids, &out[i].Value)
		}
	}
	return out, c.hideIDValues(ids)
}

// hideChangeParents empties, in place, the former and new parents the caller
// may not read.
func (c *call) hideChangeParents(changes []store.Change) error {
	var ids []*any
	for i := range changes {
		if changes[i].Key == parentKey {
			ids = append(ids, &changes[i].Before, &changes[i].After)
		}
	}
	return c.hideIDValues(ids)
}
