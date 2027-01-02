package api

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/airflow"
	"github.com/graalsystems/trica/internal/place"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/internal/search"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/tql"
	"github.com/graalsystems/trica/pkg/sdk"
)

// ------------------------------------------------------------------ schema

func (s *Server) hSchema(c *call) error { return c.json(200, s.schemaDoc()) }

func (s *Server) schemaDoc() SchemaDoc {
	reg := s.registry()
	doc := SchemaDoc{Types: []TypeDoc{}, Relations: []RelationDoc{}}
	for _, n := range reg.TypeNames() {
		doc.Types = append(doc.Types, typeDoc(reg.Types[n]))
	}
	for _, n := range sdk.SortedKeys(reg.Relations) {
		doc.Relations = append(doc.Relations, relationDoc(reg.Relations[n]))
	}
	return doc
}

func (s *Server) hSchemaType(c *call) error {
	name := c.r.PathValue("type")
	t, ok := s.registry().Types[name]
	if !ok {
		return notFound("no object type %q", name)
	}
	return c.json(200, typeDoc(t))
}

// ----------------------------------------------------------------- objects

// searchQuery builds the query to run: the caller's TQL, the sort parameter,
// and a restriction to the types the caller may read. The restriction is added
// to the syntax tree, never spliced into text.
func (c *call) searchQuery(q, sortParam, typeParam string, requireQ bool) (*tql.Query, error) {
	q = strings.TrimSpace(q)
	if requireQ && q == "" {
		return nil, badRequest("q is required")
	}
	parsed, err := tql.Parse(q)
	if err != nil {
		return nil, err
	}
	if err := checkSensitive(parsed); err != nil {
		return nil, err
	}
	if sortParam != "" {
		if len(parsed.Sort) > 0 {
			return nil, badRequest("the sort parameter and a sort: directive in q cannot be combined")
		}
		for _, part := range strings.Split(sortParam, ",") {
			desc := strings.HasPrefix(part, "-")
			f := strings.TrimPrefix(part, "-")
			if !sortFieldRe.MatchString(f) {
				return nil, badRequest("sort: %q is not a field name", part)
			}
			if Sensitive(f) {
				return nil, newErr(403, "sensitive-attribute", "the attribute %q is not exposed and cannot be queried", f)
			}
			parsed.Sort = append(parsed.Sort, tql.SortKey{Field: f, Desc: desc})
		}
	}

	if err := c.restrictTypes(parsed, typeParam); err != nil {
		return nil, err
	}
	return parsed, nil
}

// checkSensitive refuses a query that names a sensitive attribute, in a
// condition, a has: predicate or a sort key.
func checkSensitive(parsed *tql.Query) error {
	for _, f := range parsed.Fields() {
		if Sensitive(f) {
			return newErr(403, "sensitive-attribute", "the attribute %q is not exposed and cannot be queried", f)
		}
	}
	if hasSensitiveHas(parsed.Where) {
		return newErr(403, "sensitive-attribute", "a queried attribute is not exposed")
	}
	for _, k := range parsed.Sort {
		if Sensitive(k.Field) {
			return newErr(403, "sensitive-attribute", "the attribute %q is not exposed and cannot be queried", k.Field)
		}
	}
	return nil
}

// restrictTypes narrows parsed, in its syntax tree, to typeParam when set and
// to the types the caller may read.
func (c *call) restrictTypes(parsed *tql.Query, typeParam string) error {
	var types []string
	switch {
	case typeParam != "":
		if _, ok := c.s.registry().Types[typeParam]; !ok {
			return badRequest("unknown object type %q", typeParam)
		}
		if !c.s.auth.Allow(c.p, ActionRead, typeParam, "") {
			return forbidden("reading %s objects across all sites is not granted", typeParam)
		}
		types = []string{typeParam}
	default:
		allowed, all := c.readableTypes()
		if len(allowed) == 0 {
			return forbidden("no object type is readable across all sites; read objects by id")
		}
		if !all {
			types = allowed
		}
	}
	if types != nil {
		pred := tql.Pred{Field: "type", Op: tql.OpEq, Values: types}
		if parsed.Where == nil {
			parsed.Where = pred
		} else {
			parsed.Where = tql.And{Terms: []tql.Node{pred, parsed.Where}}
		}
	}
	return nil
}

func hasSensitiveHas(n tql.Node) bool {
	switch x := n.(type) {
	case tql.And:
		for _, t := range x.Terms {
			if hasSensitiveHas(t) {
				return true
			}
		}
	case tql.Or:
		for _, t := range x.Terms {
			if hasSensitiveHas(t) {
				return true
			}
		}
	case tql.Not:
		return hasSensitiveHas(x.Term)
	case tql.Pred:
		if x.Field == "has" {
			for _, v := range x.Values {
				if Sensitive(v) {
					return true
				}
			}
		}
	}
	return false
}

func (c *call) runSearch(q *tql.Query, label string, pp pageParams) error {
	res, err := c.s.searcher.SearchQuery(c.ctx(), q, label, search.Page{Limit: pp.Limit, Offset: pp.Offset})
	if err != nil {
		return err
	}
	items := objectViews(res.Items)
	// The site of each item, in one query for the page, as GET /objects/{id}
	// gives it (#100).
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	sites, err := c.s.siteIDs(c.ctx(), ids)
	if err != nil {
		return err
	}
	for i := range items {
		items[i].SiteID = sites[items[i].ID]
	}
	// The parent of each item, named when the caller may read it, so that a
	// list says what a component belongs to without a request per row.
	if err := c.nameParents(items); err != nil {
		return err
	}
	// The ids of a parent or a site the caller cannot read are left out.
	views := make([]*ObjectView, len(items))
	for i := range items {
		views[i] = &items[i]
	}
	if err := c.hideViewRefs(views...); err != nil {
		return err
	}
	c.count = res.Total
	return c.json(200, SearchPage{
		Summary: SearchSummary{Query: res.Query, Total: res.Total, ByType: res.ByType, Fuzzy: res.Fuzzy, TookMS: res.Took.Milliseconds()},
		Total:   res.Total, Limit: res.Limit, Offset: res.Offset, Items: items,
	})
}

func (s *Server) hObjects(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	v := c.r.URL.Query()
	q, err := c.searchQuery(v.Get("q"), v.Get("sort"), v.Get("type"), false)
	if err != nil {
		return err
	}
	if err := restrictMounted(q, v.Get("mounted")); err != nil {
		return err
	}
	return c.runSearch(q, v.Get("q"), pp)
}

// restrictMounted narrows parsed, in its syntax tree, to the objects with an
// open mounted_in relation (mounted=true) or without one (mounted=false), as
// the query rel.mounted_in:* does: the rack page offers only devices that are
// in no rack. An absent value leaves the query as it is.
func restrictMounted(parsed *tql.Query, mounted string) error {
	var node tql.Node
	switch mounted {
	case "":
		return nil
	case "true":
		node = tql.Pred{Field: "rel.mounted_in", Op: tql.OpEq, Values: []string{"*"}}
	case "false":
		// A laptop or a phone is never mounted: it is no candidate (ADR 0073).
		node = tql.And{Terms: []tql.Node{
			tql.Not{Term: tql.Pred{Field: "rel.mounted_in", Op: tql.OpEq, Values: []string{"*"}}},
			tql.Not{Term: tql.Pred{Field: "role", Op: tql.OpEq, Values: place.EndUserRoles}},
		}}
	default:
		return badRequest("mounted must be true or false, not %q", mounted)
	}
	if parsed.Where == nil {
		parsed.Where = node
	} else {
		parsed.Where = tql.And{Terms: []tql.Node{node, parsed.Where}}
	}
	return nil
}

func (s *Server) hSearch(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	v := c.r.URL.Query()
	q, err := c.searchQuery(v.Get("q"), "", "", true)
	if err != nil {
		return err
	}
	return c.runSearch(q, v.Get("q"), pp)
}

func (s *Server) hObject(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	at, err := optTime(c, "at")
	if err != nil {
		return err
	}
	view, err := c.objectAt(id, at)
	if err != nil {
		return err
	}
	return c.json(200, view)
}

// objectAt loads an object the caller may read, as it is now or at a date.
func (c *call) objectAt(id string, at *time.Time) (*ObjectView, error) {
	o, site, err := c.loadObject(id)
	if err != nil {
		return nil, err
	}
	view := objectView(o)
	view.SiteID = site
	if at == nil {
		return &view, c.hideViewRefs(&view)
	}
	state, err := c.s.st.AsOf(c.ctx(), id, *at)
	if err != nil {
		return nil, err
	}
	if len(state) == 0 {
		return nil, notFound("object %s had no state at %s", id, at.Format(time.RFC3339))
	}
	v := c.s.asOfView(view, o.Type, state, *at)
	return &v, c.hideViewRefs(&v)
}

// asOfView replaces the current state of view by the one at time at. System
// keys (_status, _parent) become status and parent; the display name is
// derived from the attributes of that date like the engine derives it.
func (s *Server) asOfView(view ObjectView, typ string, state map[string]any, at time.Time) ObjectView {
	attrs := map[string]any{}
	raw := map[string]json.RawMessage{}
	for k, v := range state {
		switch {
		case k == "_status":
			if st, ok := v.(string); ok {
				view.Status = st
			}
		case k == "_parent":
			if p, ok := v.(string); ok && p != "" {
				view.ParentID = &p
			} else {
				view.ParentID = nil
			}
		case strings.HasPrefix(k, "_"):
		case Sensitive(k):
		default:
			attrs[k] = v
			raw[k], _ = json.Marshal(v)
		}
	}
	view.Attributes = attrs
	view.Display, _ = reconcile.DisplayAndSearch(s.registry().Types[typ], raw)
	view.FirstSeen, view.LastSeen = nil, nil
	view.AsOf = &at
	return view
}

func (s *Server) hProvenance(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	if _, _, err := c.loadObject(id); err != nil {
		return err
	}
	out, err := c.provenance(id)
	if err != nil {
		return err
	}
	return c.json(200, out)
}

// provenance is Server.provenance without the parent ids the caller may not read.
func (c *call) provenance(id string) (*Provenance, error) {
	out, err := c.s.provenance(c.ctx(), id)
	if err != nil {
		return nil, err
	}
	var ids []*any
	for i := range out.Attributes {
		if out.Attributes[i].Key == parentKey {
			ids = append(ids, &out.Attributes[i].Value)
		}
	}
	return out, c.hideIDValues(ids)
}

// provenance reads where each attribute of an object comes from, sensitive
// attributes removed. It does not check the caller's rights.
func (s *Server) provenance(ctx context.Context, id string) (*Provenance, error) {
	vals, err := s.st.Provenance(ctx, id)
	if err != nil {
		return nil, err
	}
	claims, err := s.st.Claims(ctx, id)
	if err != nil {
		return nil, err
	}
	byKey := map[string][]store.Claim{}
	for _, cl := range redactClaims(claims) {
		byKey[cl.Key] = append(byKey[cl.Key], cl)
	}
	out := &Provenance{ObjectID: id, Attributes: []ProvenanceEntry{}}
	for _, v := range redactValues(vals) {
		e := ProvenanceEntry{Key: v.Key, Value: v.Value, Source: v.Source, Confidence: v.Confidence, Author: v.Author,
			ValidFrom: v.ValidFrom, LastSeen: v.LastSeen}
		for _, cl := range byKey[v.Key] {
			if cl.Source == v.Source {
				first := cl.FirstSeen
				e.FirstSeen = &first
				if e.LastSeen == nil {
					last := cl.LastSeen
					e.LastSeen = &last
				}
			} else {
				e.OtherClaims = append(e.OtherClaims, cl)
			}
		}
		out.Attributes = append(out.Attributes, e)
	}
	return out, nil
}

func (s *Server) hHistory(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	key := c.r.URL.Query().Get("key")
	if key != "" && Sensitive(key) {
		return newErr(403, "sensitive-attribute", "the attribute %q is not exposed", key)
	}
	if _, _, err := c.loadObject(id); err != nil {
		return err
	}
	vals, err := s.st.History(c.ctx(), id, key, maxScan)
	if err != nil {
		return err
	}
	visible, err := c.visibleValues(vals)
	if err != nil {
		return err
	}
	return c.json(200, pageOf(visible, pp, len(vals) >= maxScan))
}

func (s *Server) hObjectRelations(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	at, err := optTime(c, "at")
	if err != nil {
		return err
	}
	if _, _, err := c.loadObject(id); err != nil {
		return err
	}
	rels, err := s.st.RelationsOf(c.ctx(), id, at)
	if err != nil {
		return err
	}
	views, err := c.relationViews(id, redactRelations(rels))
	if err != nil {
		return err
	}
	return c.json(200, pageOf(views, pp, false))
}

// relationViews names the other end of each relation and drops the relations
// whose other end the caller may not read.
func (c *call) relationViews(self string, rels []store.Relation) ([]RelationView, error) {
	ids := make([]string, 0, len(rels))
	for _, r := range rels {
		ids = append(ids, otherEnd(r, self))
	}
	refs, err := c.visibleRefs(ids)
	if err != nil {
		return nil, err
	}
	out := []RelationView{}
	for _, r := range rels {
		other := otherEnd(r, self)
		ref, ok := refs[other]
		if !ok {
			continue
		}
		dir := "out"
		if r.ToID == self {
			dir = "in"
		}
		out = append(out, RelationView{Relation: r, Direction: dir, Other: ref})
	}
	return out, nil
}

func otherEnd(r store.Relation, self string) string {
	if r.FromID == self {
		return r.ToID
	}
	return r.FromID
}

// visibleRefs loads the objects with these ids and keeps the ones the caller
// may read (type and site checked).
// maxDeviceDepth bounds the walk from a component up to its device: a disk
// sits in a controller that sits in the server, nothing in the schema nests
// deeper.
const maxDeviceDepth = 4

// nameParents sets Parent on each item that has one, and Device when that
// parent is not itself a device: the nearest device above it (a disk's server,
// above the controller it sits in). An object the caller may not read is never
// named, and the walk stops there.
func (c *call) nameParents(items []ObjectView) error {
	var ids []string
	for _, it := range items {
		if it.ParentID != nil {
			ids = append(ids, *it.ParentID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ends, err := c.visibleEnds(ids)
	if err != nil {
		return err
	}
	// Walk up from the parents that are not devices, one query per level.
	device := map[string]string{} // parent id -> its nearest device id
	cursor := map[string]string{} // parent id -> the object reached so far
	for id, e := range ends {
		if e.Type != "device" && e.ParentID != "" {
			cursor[id] = e.ParentID
		}
	}
	for depth := 0; depth < maxDeviceDepth && len(cursor) > 0; depth++ {
		var next []string
		for _, up := range cursor {
			if _, ok := ends[up]; !ok {
				next = append(next, up)
			}
		}
		more, err := c.visibleEnds(next)
		if err != nil {
			return err
		}
		for id, e := range more {
			ends[id] = e
		}
		for from, up := range cursor {
			e, ok := ends[up]
			switch {
			case !ok:
				delete(cursor, from) // not readable: say nothing
			case e.Type == "device":
				device[from] = up
				delete(cursor, from)
			case e.ParentID == "":
				delete(cursor, from)
			default:
				cursor[from] = e.ParentID
			}
		}
	}
	for i := range items {
		if items[i].ParentID == nil {
			continue
		}
		e, ok := ends[*items[i].ParentID]
		if !ok {
			continue
		}
		items[i].Parent = &ObjectRef{ID: e.ID, Type: e.Type, Display: e.Display}
		if d, ok := device[e.ID]; ok {
			de := ends[d]
			items[i].Device = &ObjectRef{ID: de.ID, Type: de.Type, Display: de.Display}
		}
	}
	return nil
}

func (c *call) visibleRefs(ids []string) (map[string]ObjectRef, error) {
	ends, err := c.visibleEnds(ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ObjectRef, len(ends))
	for id, e := range ends {
		out[id] = ObjectRef{ID: e.ID, Type: e.Type, Display: e.Display}
	}
	return out, nil
}

// visibleEnds is visibleRefs with the parent and the site of each object.
func (c *call) visibleEnds(ids []string) (map[string]RelationEnd, error) {
	objs, sites, err := c.visibleObjects(ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]RelationEnd, len(objs))
	for id, o := range objs {
		e := RelationEnd{ID: o.ID, Type: o.Type, Display: o.Display, SiteID: sites[id]}
		if o.ParentID != nil {
			e.ParentID = *o.ParentID
		}
		out[id] = e
	}
	return out, nil
}

// visibleObjects loads the objects with these ids and keeps the ones the
// caller may read, with the site of each.
func (c *call) visibleObjects(ids []string) (map[string]*store.Object, map[string]string, error) {
	out := map[string]*store.Object{}
	if len(ids) == 0 {
		return out, nil, nil
	}
	objs, err := c.s.st.Objects(c.ctx(), ids)
	if err != nil {
		return nil, nil, err
	}
	objIDs := make([]string, 0, len(objs))
	for _, o := range objs {
		objIDs = append(objIDs, o.ID)
	}
	sites, err := c.s.siteIDs(c.ctx(), objIDs)
	if err != nil {
		return nil, nil, err
	}
	for _, o := range objs {
		if c.s.auth.Allow(c.p, ActionRead, o.Type, sites[o.ID]) {
			out[o.ID] = o
		}
	}
	return out, sites, nil
}

// rackItems builds what an elevation needs for the devices of these
// mounted_in relations of rack, in three queries whatever the number of
// devices (finding #42). A device the caller may not read is left out; the
// order of the relations is kept.
func (c *call) rackItems(rack *store.Object, mounts []store.Relation) ([]RackItem, error) {
	s := c.s
	devices := make([]string, 0, len(mounts))
	for _, m := range mounts {
		devices = append(devices, m.FromID)
	}
	models, err := s.st.CurrentRelationsFrom(c.ctx(), "instance_of", devices)
	if err != nil {
		return nil, err
	}
	modelOf := map[string]string{}
	ids := append([]string(nil), devices...)
	for from, r := range modelRelations(models) {
		modelOf[from] = r.ToID
		ids = append(ids, r.ToID)
	}
	var declared map[string]bool
	if s.lib != nil {
		claims, err := s.st.RelationClaims(c.ctx(), "instance_of", devices)
		if err != nil {
			return nil, err
		}
		declared = declaredDevices(claims)
	}
	objs, sites, err := c.visibleObjects(ids)
	if err != nil {
		return nil, err
	}
	parts, err := c.partsHealth(devices, objs, sites)
	if err != nil {
		return nil, err
	}
	readable := make([]string, 0, len(devices))
	for _, id := range devices {
		if _, ok := objs[id]; ok {
			readable = append(readable, id)
		}
	}
	fans, err := c.partsAirflow(readable, sites)
	if err != nil {
		return nil, err
	}
	frontAisle := strAttr(rack, "front_aisle")
	items := []RackItem{}
	for _, m := range mounts {
		d, ok := objs[m.FromID]
		if !ok {
			continue
		}
		it := RackItem{Device: ObjectRef{ID: d.ID, Type: d.Type, Display: d.Display}, Position: number(m.Attrs["position"])}
		if f, _ := m.Attrs["face"].(string); f == "front" || f == "rear" {
			it.Face = f
		}
		in := airflow.Input{FrontAisle: frontAisle, Face: it.Face, Mounted: true, Device: strAttr(d, "airflow"), ModelDeclared: declared[d.ID], Parts: fans[d.ID]}
		if t, ok := objs[modelOf[d.ID]]; ok {
			in.Model = s.modelAirflow(t)
			attrs := redactMap(t.Attrs)
			it.Model = &ObjectRef{ID: t.ID, Type: t.Type, Display: t.Display}
			it.UHeight = positive(number(attrs["u_height"]))
			it.FullDepth = attrs["full_depth"] == true
			it.ModelName, _ = attrs["model"].(string)
			slug, _ := attrs["slug"].(string)
			it.FrontImage, it.RearImage = s.faceImage(slug, "front"), s.faceImage(slug, "rear")
			// A model a person just chose may not be described yet (the
			// library's next pass does it): the library says its height.
			lm := s.libraryModel(slug)
			if lm != nil && it.UHeight == nil {
				it.UHeight, it.FullDepth = positive(&lm.UHeight), lm.FullDepth
				if it.ModelName == "" {
					it.ModelName = lm.Model
				}
			}
			if it.UHeight == nil && (lm != nil || number(attrs["u_height"]) != nil) {
				// The model occupies no rack unit: a desktop device on a shelf (ADR 0068).
				it.Desktop = true
				if lm != nil {
					it.UHeight = shelfHeightU(lm.HeightMM)
				}
			}
		}
		da := redactMap(d.Attrs)
		if !declared[d.ID] {
			it.VariantUncertain, it.Variants = s.uncertainVariant(da)
		}
		it.Role, _ = da["role"].(string)
		it.Health, _ = da["health"].(string)
		it.PartsHealth = parts[d.ID]
		// A device nobody knows the model of (a PDU, a shelf) can carry its
		// own height; the model's wins when it has one. A model of height 0
		// (a desktop NAS, a wall access point: ADR 0056) has none.
		if own := positive(number(redactMap(d.Attrs)["u_height"])); own != nil && (it.UHeight == nil || it.Desktop) {
			it.UHeight = own
		}
		check := checkView(airflow.Check(in))
		it.Airflow = &check
		items = append(items, it)
	}
	return items, nil
}

// hRackContents lists the devices mounted in a rack with their position, face
// and model, in three queries whatever the number of devices (finding #42).
func (s *Server) hRackContents(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	rack, _, err := c.loadObject(id)
	if err != nil {
		return err
	}
	if rack.Type != "rack" {
		return notFound("%s is a %s, not a rack", id, rack.Type)
	}
	rels, err := s.st.RelationsOf(c.ctx(), id, nil)
	if err != nil {
		return err
	}
	var mounts []store.Relation
	for _, r := range redactRelations(rels) {
		if r.Type == "mounted_in" && r.ToID == id {
			mounts = append(mounts, r)
		}
	}
	items, err := c.rackItems(rack, mounts)
	if err != nil {
		return err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Position, items[j].Position
		if (a == nil) != (b == nil) {
			return a != nil
		}
		if a != nil && *a != *b {
			return *a < *b
		}
		return items[i].Device.Display < items[j].Device.Display
	})
	return c.json(200, pageOf(items, pp, false))
}

// partDepth is how deep parts are looked for below a device: a module, its
// fans, and a fan's own sensor.
const partDepth = 3

// healthRank orders the health values a part rolls up; others do not count
// (unknown says nothing, absent is an empty slot).
var healthRank = map[string]int{"ok": 1, "warning": 2, "critical": 3}

// partsHealth is the worst health of the parts of each device, among the
// parts the caller may read. A part is in its device's site.
func (c *call) partsHealth(devices []string, objs map[string]*store.Object, sites map[string]string) (map[string]string, error) {
	var readable []string
	for _, id := range devices {
		if _, ok := objs[id]; ok {
			readable = append(readable, id)
		}
	}
	vals, err := c.s.st.DescendantValues(c.ctx(), readable, "health", partDepth)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, v := range vals {
		if v.Status == "absent" || healthRank[v.Value] == 0 || !c.s.auth.Allow(c.p, ActionRead, v.Type, sites[v.Root]) {
			continue
		}
		if healthRank[v.Value] > healthRank[out[v.Root]] {
			out[v.Root] = v.Value
		}
	}
	return out, nil
}

// number reads a JSON number attribute; anything else is unknown.
// positive returns f, or nil when it is nil or not above 0: a height of 0 U
// means "occupies no rack unit", which a rack elevation cannot draw, so the
// device's own height (or none) applies instead.
func positive(f *float64) *float64 {
	if f == nil || *f <= 0 {
		return nil
	}
	return f
}

func number(v any) *float64 {
	switch n := v.(type) {
	case float64:
		return &n
	case int:
		f := float64(n)
		return &f
	case int64:
		f := float64(n)
		return &f
	}
	return nil
}

// maxRelationTypes bounds the type list of a bulk relation read.
const maxRelationTypes = 8

// hRelations lists the current relations of some types across the inventory,
// with both ends named. A relation is listed only when the caller may read
// both of its ends, like the relations of one object.
func (s *Server) hRelations(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	raw := c.r.URL.Query().Get("type")
	if raw == "" {
		return badRequest("type is required: one or more relation types, comma separated")
	}
	names := strings.Split(raw, ",")
	if len(names) > maxRelationTypes {
		return badRequest("type lists at most %d relation types", maxRelationTypes)
	}
	reg := s.registry()
	for i, n := range names {
		names[i] = strings.TrimSpace(n)
		if _, ok := reg.Relations[names[i]]; !ok {
			return badRequest("%q is not a relation type of the registry", names[i])
		}
	}
	rels, err := s.st.CurrentRelationsOfTypes(c.ctx(), names, maxScan)
	if err != nil {
		return err
	}
	rels = redactRelations(rels)
	ids := make([]string, 0, 2*len(rels))
	for _, r := range rels {
		ids = append(ids, r.FromID, r.ToID)
	}
	ends, err := c.visibleEnds(ids)
	if err != nil {
		return err
	}
	out := []RelationLink{}
	for _, r := range rels {
		from, okF := ends[r.FromID]
		to, okT := ends[r.ToID]
		if okF && okT {
			out = append(out, RelationLink{Relation: r, From: from, To: to})
		}
	}
	if err := c.hideEndRefs(out); err != nil {
		return err
	}
	c.count = len(out)
	return c.json(200, pageOf(out, pp, len(rels) >= maxScan))
}

// changeParams reads from and to; from is required for the global feed.
func (c *call) changeParams(requireFrom bool) (from, to time.Time, err error) {
	f, err := optTime(c, "from")
	if err != nil {
		return from, to, err
	}
	switch {
	case f != nil:
		from = *f
	case requireFrom:
		return from, to, badRequest("from is required")
	default:
		from = time.Unix(0, 0).UTC()
	}
	t, err := optTime(c, "to")
	if err != nil {
		return from, to, err
	}
	if t != nil {
		to = *t
	} else {
		to = c.s.now().UTC()
	}
	if to.Before(from) {
		return from, to, badRequest("to must not be before from")
	}
	return from, to, nil
}

func (s *Server) hTimeline(c *call) error {
	id, err := c.idParam()
	if err != nil {
		return err
	}
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	from, to, err := c.changeParams(false)
	if err != nil {
		return err
	}
	if _, _, err := c.loadObject(id); err != nil {
		return err
	}
	changes, err := s.st.Changes(c.ctx(), from, to, id, maxScan)
	if err != nil {
		return err
	}
	visible := redactChanges(changes)
	if err := c.hideChangeParents(visible); err != nil {
		return err
	}
	return c.json(200, pageOf(visible, pp, len(changes) >= maxScan))
}

func (s *Server) hChanges(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	from, to, err := c.changeParams(true)
	if err != nil {
		return err
	}
	object := ""
	if v := c.r.URL.Query().Get("object"); v != "" {
		if object, err = parseUUID(v, "object"); err != nil {
			return err
		}
	}
	changes, err := s.st.Changes(c.ctx(), from, to, object, maxScan)
	if err != nil {
		return err
	}
	changes = redactChanges(changes)
	changes, err = c.filterChanges(changes)
	if err != nil {
		return err
	}
	return c.json(200, pageOf(changes, pp, false))
}

// filterChanges keeps the changes on objects the caller may read. A relation
// change keeps its place in the feed but loses other_id when the caller may not
// read the other end, and a move loses the parent the caller may not read: the
// id of an unreadable object is not disclosed.
func (c *call) filterChanges(in []store.Change) ([]store.Change, error) {
	seen := map[string]bool{}
	var ids, others []string
	for _, ch := range in {
		if !seen[ch.ObjectID] {
			seen[ch.ObjectID] = true
			ids = append(ids, ch.ObjectID)
		}
	}
	sites, err := c.s.siteIDs(c.ctx(), ids)
	if err != nil {
		return nil, err
	}
	kept := []store.Change{}
	seenOther := map[string]bool{}
	for _, ch := range in {
		if c.s.auth.Allow(c.p, ActionRead, ch.Type, sites[ch.ObjectID]) {
			kept = append(kept, ch)
			if ch.OtherID != "" && !seenOther[ch.OtherID] {
				seenOther[ch.OtherID] = true
				others = append(others, ch.OtherID)
			}
		}
	}
	if err := c.hideChangeParents(kept); err != nil {
		return nil, err
	}
	if len(others) == 0 {
		return kept, nil
	}
	objs, err := c.s.st.Objects(c.ctx(), others)
	if err != nil {
		return nil, err
	}
	types := map[string]string{}
	for _, o := range objs {
		types[o.ID] = o.Type
	}
	osites, err := c.s.siteIDs(c.ctx(), others)
	if err != nil {
		return nil, err
	}
	for i := range kept {
		if id := kept[i].OtherID; id != "" && !c.s.auth.Allow(c.p, ActionRead, types[id], osites[id]) {
			kept[i].OtherID = ""
		}
	}
	return kept, nil
}

func (s *Server) hWhoHad(c *call) error {
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	v := c.r.URL.Query()
	key, value := v.Get("key"), v.Get("value")
	if key == "" || value == "" {
		return badRequest("key and value are required")
	}
	if !nameRe.MatchString(key) {
		return badRequest("key must be an attribute name")
	}
	if Sensitive(key) {
		return newErr(403, "sensitive-attribute", "the attribute %q is not exposed", key)
	}
	at, err := optTime(c, "at")
	if err != nil {
		return err
	}
	var vals []store.Value
	var ids []string
	for _, cand := range s.valueForms(key, value) {
		vs, is, err := s.st.WhoHad(c.ctx(), key, cand, at)
		if err != nil {
			return err
		}
		vals, ids = append(vals, vs...), append(ids, is...)
	}
	refs, err := c.visibleRefs(ids)
	if err != nil {
		return err
	}
	items := []WhoHadItem{}
	for i, val := range vals {
		if ref, ok := refs[ids[i]]; ok {
			items = append(items, WhoHadItem{Object: ref, Value: val})
		}
	}
	return c.json(200, pageOf(items, pp, len(vals) >= 200))
}

// valueForms returns the spellings of value under which it may be stored: the
// text as given and its canonical form for every address-like attribute
// called key ("AA-BB-CC-00-00-01" is stored "aa:bb:cc:00:00:01").
func (s *Server) valueForms(key, value string) []string {
	forms := []string{value}
	for _, t := range s.registry().Types {
		a, ok := t.Attributes[key]
		if !ok || (a.Kind != schema.IP && a.Kind != schema.MAC && a.Kind != schema.Prefix) {
			continue
		}
		if n, err := schema.Normalize(a, value); err == nil {
			if ns, ok := n.(string); ok && !contains(forms, ns) {
				forms = append(forms, ns)
			}
		}
	}
	return forms
}

var sortFieldRe = regexp.MustCompile(`^[a-z_][a-z0-9_.]*$`)
