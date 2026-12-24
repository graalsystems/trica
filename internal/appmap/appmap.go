package appmap

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/schema"
)

// The errors Map answers with.
var (
	// ErrNotFound: the focus is no application the caller may read. An
	// application that does not exist and one that is not readable are not
	// told apart.
	ErrNotFound = errors.New("appmap: no such application")
	// ErrFilter: the filter is unknown, or contradicts DeclaredOnly.
	ErrFilter = errors.New("appmap: invalid filter")
)

// Filters on the links, for the review of what is declared against what is
// observed.
const (
	// FilterUndeclared keeps the links that have evidence and no declaration.
	FilterUndeclared = "undeclared"
	// FilterUnevidenced keeps the declared links nothing gives evidence of.
	FilterUnevidenced = "unevidenced"
)

// DefaultMembers bounds the relations listed under each link of a focused map.
const DefaultMembers = 50

// Options are what a map needs besides the index.
type Options struct {
	// Allow says whether the caller reads objects of a type in a site ("" for
	// an object in no site). It is required.
	Allow func(objType, site string) bool
	// Focus is the id of one application: the map is then it, the
	// applications it is linked to, those links and the relations behind them.
	Focus string
	// DeclaredOnly leaves the evidence links (relies_on) out.
	DeclaredOnly bool
	// Filter is "" (every link), FilterUndeclared or FilterUnevidenced.
	Filter string
	// Members bounds the relations listed per link of a focused map
	// (DefaultMembers when zero).
	Members int
}

// Map is the applications and the links between them.
type Map struct {
	Applications []App  `json:"applications"`
	Links        []Link `json:"links"`
	Notes        Notes  `json:"notes"`
}

// App is one application. Every figure counts only what the caller may read.
type App struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Display     string `json:"display"`
	Domain      string `json:"domain,omitempty"`
	Criticality string `json:"criticality,omitempty"`
	Hosting     string `json:"hosting,omitempty"`
	Owner       string `json:"owner,omitempty"`
	// Instances counts the instances per environment ("" when an instance
	// names none).
	Instances map[string]int `json:"instances"`
	// Health is the worst health the instances report, "" when none does.
	Health   string `json:"health,omitempty"`
	LinksIn  int    `json:"links_in"`
	LinksOut int    `json:"links_out"`
}

// Link is every relation from one application to another, rolled up.
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Kinds counts the relations per type (depends_on, calls, relies_on).
	Kinds map[string]int `json:"kinds"`
	// Impact is the strongest impact mode among the relations, "" for a link
	// that is evidence only.
	Impact string `json:"impact,omitempty"`
	// Declared says a depends_on or calls relation is among them.
	Declared bool `json:"declared"`
	// Evidence counts, per kind of evidence, the relies_on relations that
	// carry it. A relation carries the evidence of the source that won its
	// current row, not the union of what every source saw (ADR 0075).
	Evidence map[string]int `json:"evidence"`
	// Level is the strongest level of the evidence: high, medium or low.
	Level string `json:"level,omitempty"`
	// Confidence is the strongest confidence among the relations.
	Confidence string `json:"confidence"`
	// Members are the relations behind the link, on a focused map only, at
	// most Options.Members of MembersTotal.
	Members      []Member `json:"members,omitempty"`
	MembersTotal int      `json:"members_total,omitempty"`

	// declaredConfidence is Confidence over the declarations alone.
	declaredConfidence string
}

// Member is one relation behind a link.
type Member struct {
	Type       string         `json:"type"`
	From       Ref            `json:"from"`
	To         Ref            `json:"to"`
	Source     string         `json:"source"`
	Confidence string         `json:"confidence"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// Ref names one end of a member.
type Ref struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Display string `json:"display"`
}

// Notes says what the map leaves out.
type Notes struct {
	// Unresolved counts the relations the caller reads with one end it cannot
	// place in an application (a workload no instance runs on, a dependency
	// on a device): they are no link. On a focused map, those of the
	// application only.
	Unresolved int `json:"unresolved"`
}

// view is one map being computed.
type view struct {
	ix  *Index
	opt Options
	can map[string]bool
}

func (v *view) readable(id string) bool {
	if r, ok := v.can[id]; ok {
		return r
	}
	n := v.ix.node(id)
	r := n != nil && v.opt.Allow(n.Type, v.ix.site(id))
	v.can[id] = r
	return r
}

// appsOf lists the applications the paths lead the caller to, sorted.
func (v *view) appsOf(paths []path) []string {
	var out []string
	for _, p := range paths {
		if !slices.ContainsFunc(p, func(id string) bool { return !v.readable(id) }) {
			out = append(out, p.app())
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type pair struct{ from, to string }

// Map computes the map the caller may see.
func (ix *Index) Map(opt Options) (*Map, error) {
	switch {
	case opt.Filter != "" && opt.Filter != FilterUndeclared && opt.Filter != FilterUnevidenced:
		return nil, ErrFilter
	case opt.Filter == FilterUndeclared && opt.DeclaredOnly:
		return nil, ErrFilter
	}
	if opt.Members <= 0 {
		opt.Members = DefaultMembers
	}
	v := &view{ix: ix, opt: opt, can: map[string]bool{}}
	if opt.Focus != "" && (ix.typeOf(opt.Focus) != typeApplication || !v.readable(opt.Focus)) {
		return nil, ErrNotFound
	}

	m := &Map{Applications: []App{}, Links: []Link{}}
	links := map[pair]*Link{}
	members := map[pair][]Member{}
	for _, r := range ix.rels {
		// A relation is seen by who reads both its ends, like in the
		// relations of an object.
		if !v.readable(r.edge.From) || !v.readable(r.edge.To) {
			continue
		}
		froms, tos := v.appsOf(r.from), v.appsOf(r.to)
		if len(froms) == 0 || len(tos) == 0 {
			// The same whether nothing places the end or only something the
			// caller may not read does: the count must not tell which.
			if (!opt.DeclaredOnly || r.edge.Type != schema.ReliesOn) && (opt.Focus == "" || slices.Contains(froms, opt.Focus) || slices.Contains(tos, opt.Focus)) {
				m.Notes.Unresolved++
			}
			continue
		}
		for _, from := range froms {
			for _, to := range tos {
				if from == to || (opt.Focus != "" && from != opt.Focus && to != opt.Focus) {
					continue
				}
				k := pair{from, to}
				l := links[k]
				if l == nil {
					l = &Link{From: from, To: to, Kinds: map[string]int{}, Evidence: map[string]int{}}
					links[k] = l
				}
				add(l, r.edge)
				if opt.Focus != "" && (!opt.DeclaredOnly || r.edge.Type != schema.ReliesOn) {
					members[k] = append(members[k], v.member(r.edge))
				}
			}
		}
	}

	in, out, near := map[string]int{}, map[string]int{}, map[string]bool{}
	for k, l := range links {
		if !keep(l, opt.Filter) {
			continue
		}
		if opt.DeclaredOnly {
			if !l.Declared {
				continue
			}
			// The evidence of a declared link is left out with the rest.
			delete(l.Kinds, schema.ReliesOn)
			l.Evidence, l.Level, l.Confidence = map[string]int{}, "", l.declaredConfidence
		}
		if opt.Focus != "" {
			list := members[k]
			slices.SortFunc(list, compareMembers)
			l.MembersTotal = len(list)
			l.Members = list[:min(len(list), opt.Members)]
		}
		m.Links = append(m.Links, *l)
		out[k.from]++
		in[k.to]++
		near[k.from], near[k.to] = true, true
	}
	for _, id := range ix.apps {
		if !v.readable(id) || (opt.Focus != "" && id != opt.Focus && !near[id]) {
			continue
		}
		a := v.app(id)
		a.LinksIn, a.LinksOut = in[id], out[id]
		m.Applications = append(m.Applications, a)
	}
	slices.SortFunc(m.Applications, func(a, b App) int {
		return cmp.Or(strings.Compare(a.Display, b.Display), strings.Compare(a.ID, b.ID))
	})
	slices.SortFunc(m.Links, func(a, b Link) int {
		return cmp.Or(strings.Compare(ix.display(a.From), ix.display(b.From)), strings.Compare(a.From, b.From),
			strings.Compare(ix.display(a.To), ix.display(b.To)), strings.Compare(a.To, b.To))
	})
	return m, nil
}

func keep(l *Link, filter string) bool {
	switch filter {
	case FilterUndeclared:
		return !l.Declared
	case FilterUnevidenced:
		return l.Declared && l.Kinds[schema.ReliesOn] == 0
	}
	return true
}

func add(l *Link, e graph.Edge) {
	l.Kinds[e.Type]++
	l.Confidence = stronger(l.Confidence, e.Confidence)
	if e.Type == schema.ReliesOn {
		for _, k := range values(e.Attrs["evidence"]) {
			l.Evidence[k]++
		}
		if level, _ := e.Attrs["level"].(string); rank(levels, level) > rank(levels, l.Level) {
			l.Level = level
		}
		return
	}
	l.Declared = true
	l.declaredConfidence = stronger(l.declaredConfidence, e.Confidence)
	if rank(impacts, e.Impact) > rank(impacts, l.Impact) {
		l.Impact = e.Impact
	}
}

// Each list is ordered from the weakest to the strongest.
var (
	levels      = []string{"low", "medium", "high"}
	confidences = []string{"deduced", "observed", "declared"}
	impacts     = []string{schema.ImpactDegrade, schema.ImpactToFrom}
	healths     = []string{"Healthy", "Unknown", "Suspended", "Progressing", "Degraded", "Missing"}
)

func rank(order []string, v string) int { return slices.Index(order, v) + 1 }

func stronger(a, b string) string {
	if rank(confidences, b) > rank(confidences, a) {
		return b
	}
	return a
}

// values reads a list attribute, as stored ([]any) or as built in memory.
func values(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		var out []string
		for _, e := range l {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (ix *Index) display(id string) string {
	if n := ix.node(id); n != nil {
		return n.Display
	}
	return id
}

func (v *view) member(e graph.Edge) Member {
	ref := func(id string) Ref { return Ref{ID: id, Type: v.ix.typeOf(id), Display: v.ix.display(id)} }
	return Member{Type: e.Type, From: ref(e.From), To: ref(e.To), Source: e.Source, Confidence: e.Confidence, Attributes: e.Attrs}
}

func compareMembers(a, b Member) int {
	return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.From.Display, b.From.Display), strings.Compare(a.From.ID, b.From.ID),
		strings.Compare(a.To.Display, b.To.Display), strings.Compare(a.To.ID, b.To.ID))
}

func (v *view) app(id string) App {
	n := v.ix.node(id)
	text := func(k string) string { s, _ := n.Attrs[k].(string); return s }
	a := App{ID: id, Name: text("name"), Display: n.Display, Domain: text("domain"), Criticality: text("criticality"),
		Hosting: text("hosting"), Owner: v.owner(n), Instances: map[string]int{}}
	for _, p := range v.ix.instances[id] {
		if slices.ContainsFunc(p, func(id string) bool { return !v.readable(id) }) {
			continue
		}
		inst := v.ix.node(p[0])
		env, _ := inst.Attrs["environment"].(string)
		a.Instances[env]++
		if h, _ := inst.Attrs["health"].(string); rank(healths, h) > rank(healths, a.Health) {
			a.Health = h
		}
	}
	return a
}

// owner names who owns an application, to a caller who may read them: the
// teams and people it is owned_by, else what its owner attribute says, which
// is the name of a team or the address of a person.
func (v *view) owner(app *graph.Node) string {
	var names []string
	linked := false
	for _, e := range v.ix.Snap.Out[app.ID] {
		if e.Type != "owned_by" {
			continue
		}
		linked = true
		if v.readable(e.To) {
			names = append(names, v.ix.display(e.To))
		}
	}
	if linked {
		slices.Sort(names)
		return strings.Join(names, ", ")
	}
	name, _ := app.Attrs["owner"].(string)
	typ := typeTeam
	if strings.Contains(name, "@") {
		typ = typePerson
	}
	if name == "" || !v.opt.Allow(typ, "") {
		return ""
	}
	return name
}
