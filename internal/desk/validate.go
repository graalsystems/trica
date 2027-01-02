package desk

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/auth"
)

// amountKey is the word a condition reads the amount of a request with.
const amountKey = "amount"

var (
	keyPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	emailPattern    = regexp.MustCompile(`^[^@\s]+@[^@\s]+$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
	langPattern     = regexp.MustCompile(`^[a-z]{2}$`)
)

// checker collects the problems of a bundle.
type checker struct {
	b    *Bundle
	errs []error
}

func (c *checker) failf(where, format string, a ...any) {
	c.errs = append(c.errs, fmt.Errorf("%s: "+format, append([]any{where}, a...)...))
}

// Validate says whether the definitions make sense: every name points somewhere, what
// must be said is said, every condition can be read, and every request that can be filed
// finds an approval line and somebody to decide it. It returns all the problems it finds,
// joined.
func (b *Bundle) Validate() error {
	c := &checker{b: b}
	c.groups()
	c.providers()
	c.catalogs()
	c.categories()
	if len(b.Types) == 0 {
		c.failf("types", "the definitions declare no request type")
	}
	seen := map[string]bool{}
	general := ""
	for i := range b.Types {
		t := &b.Types[i]
		c.unique("types", "type", t.Key, seen)
		if t.General {
			if general != "" {
				c.failf("type "+t.Key, "types[].general: %q is already the general type: at most one type has general: true", general)
			}
			general = t.Key
		}
		before := len(c.errs)
		c.requestType(t)
		// The proofs read what the checks above have found to be well formed.
		if len(c.errs) == before {
			c.routes(t)
		}
	}
	return errors.Join(c.errs...)
}

// unique checks the form of a key and that it was not seen before.
func (c *checker) unique(where, what, key string, seen map[string]bool) {
	switch {
	case key == "":
		c.failf(where, "a %s has no key", what)
		return
	case !keyPattern.MatchString(key):
		c.failf(where, "%s key %q: want lower case letters, digits, - and _, at most 64", what, key)
	case seen[key]:
		c.failf(where, "%s key %q is declared twice", what, key)
	}
	seen[key] = true
}

// text checks a label: by language, with English whenever anything is written.
func (c *checker) text(where, name string, t Text, required bool) {
	if (required || len(t) > 0) && t["en"] == "" {
		c.failf(where, "%s needs an English text (en)", name)
	}
	for _, lang := range slices.Sorted(maps.Keys(t)) {
		if !langPattern.MatchString(lang) || t[lang] == "" {
			c.failf(where, "%s: %q wants a two-letter language code and a text", name, lang)
		}
	}
}

func (c *checker) groups() {
	for _, name := range slices.Sorted(maps.Keys(c.b.Groups)) {
		g, where := c.b.Groups[name], "group "+name
		if name == Everyone {
			c.failf(where, "%q is reserved and cannot be declared", Everyone)
		} else if !keyPattern.MatchString(name) {
			c.failf(where, "a name is lower case letters, digits, - and _, at most 64")
		}
		c.text(where, "label", g.Label, true)
		if len(g.Members) == 0 && len(g.Sources) == 0 {
			c.failf(where, "has no member")
		}
		seen := map[string]bool{}
		for _, m := range g.Members {
			lower := strings.ToLower(m)
			if !emailPattern.MatchString(m) {
				c.failf(where, "member %q is not an e-mail address", m)
			} else if seen[lower] {
				c.failf(where, "member %q is listed twice", m)
			}
			seen[lower] = true
		}
		sources := map[string]bool{}
		for _, s := range g.Sources {
			if err := auth.ValidTokenSource(s); err != nil {
				c.failf(where, "source %q is not a source a token can be bound to (kind:name)", s)
			} else if sources[s] {
				c.failf(where, "source %q is listed twice", s)
			}
			sources[s] = true
		}
	}
}

func (c *checker) hasCategory(key string) bool {
	return slices.ContainsFunc(c.b.Categories, func(k Category) bool { return k.Key == key })
}

func (c *checker) categoryKeys() string {
	keys := make([]string, 0, len(c.b.Categories))
	for _, k := range c.b.Categories {
		keys = append(keys, k.Key)
	}
	if len(keys) == 0 {
		return "none is declared"
	}
	return "one of " + strings.Join(keys, ", ")
}

// categories checks the groups of the portal home: a key each, a title, an icon of the
// closed list.
func (c *checker) categories() {
	seen := map[string]bool{}
	for i, k := range c.b.Categories {
		where := fmt.Sprintf("categories[%d]", i)
		if k.Key != "" {
			where = "category " + k.Key
		}
		c.unique(where, "category", k.Key, seen)
		c.text(where, "title", k.Title, true)
		c.text(where, "description", k.Description, false)
		if k.Icon != "" && !slices.Contains(CategoryIcons, k.Icon) {
			c.failf(where, "categories[].icon: %q is not one of %s", k.Icon, strings.Join(CategoryIcons, ", "))
		}
	}
}

// keywords checks the search words of a type: by language, none empty.
func (c *checker) keywords(where string, kw Keywords) {
	for _, lang := range slices.Sorted(maps.Keys(kw)) {
		if !langPattern.MatchString(lang) {
			c.failf(where, "types[].keywords: %q wants a two-letter language code", lang)
		}
		for _, w := range kw[lang] {
			if strings.TrimSpace(w) == "" {
				c.failf(where, "types[].keywords.%s: a keyword is empty", lang)
			}
		}
	}
}

// agents checks what software agents may do on a type.
func (c *checker) agents(where string, t *RequestType) {
	a := t.Agents
	if a == nil {
		return
	}
	if a.Mode == "" {
		c.failf(where, "agents needs a mode (none, analysis, act)")
	}
	for _, g := range a.Groups {
		c.group(where+", agents.groups", g, false)
	}
	if a.Mode != AgentsAct && (len(a.Groups) > 0 || a.MayResolve) {
		c.failf(where, "agents.groups and agents.may_resolve go with mode act")
	}
	if t.Restricted && a.Mode != AgentsNone {
		c.failf(where, "no agent works a restricted type: agents.mode is none")
	}
}

func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func (c *checker) providers() {
	for _, name := range slices.Sorted(maps.Keys(c.b.Providers)) {
		p, where := c.b.Providers[name], "provider "+name
		if !keyPattern.MatchString(name) {
			c.failf(where, "a name is lower case letters, digits, - and _, at most 64")
		}
		c.text(where, "label", p.Label, true)
		if p.Adapter == "" {
			c.failf(where, "needs an adapter (manual, glpi)")
		}
		if p.Adapter == "glpi" && p.URL == "" {
			c.failf(where, "the glpi adapter needs a url")
		}
		for _, u := range []struct{ name, value string }{
			{"url", p.URL}, {"new_ticket_url", p.NewTicketURL}, {"link_template", p.LinkTemplate},
		} {
			if u.value != "" && !webURL(strings.ReplaceAll(u.value, "{ref}", "1")) {
				c.failf(where, "%s is not an http(s) URL", u.name)
			}
		}
		if p.LinkTemplate != "" && !strings.Contains(p.LinkTemplate, "{ref}") {
			c.failf(where, "link_template needs {ref}")
		}
		if _, err := regexp.Compile(p.RefPattern); err != nil {
			c.failf(where, "ref_pattern: %v", err)
		}
	}
}

func (c *checker) catalogs() {
	for _, name := range slices.Sorted(maps.Keys(c.b.Catalogs)) {
		items, where := c.b.Catalogs[name], "catalog "+name
		if !keyPattern.MatchString(name) {
			c.failf(where, "a name is lower case letters, digits, - and _, at most 64")
		}
		if len(items) == 0 {
			c.failf(where, "has no item")
		}
		seen := map[string]bool{}
		for _, it := range items {
			c.unique(where, "item", it.Key, seen)
			at := where + ", item " + it.Key
			c.text(at, "label", it.Label, true)
			switch {
			case it.PriceCents == nil:
				if it.Currency != "" {
					c.failf(at, "has a currency and no price_cents")
				}
			case *it.PriceCents < 0 || *it.PriceCents > maxSafe:
				c.failf(at, "price_cents is out of range")
			case !currencyPattern.MatchString(it.Currency):
				c.failf(at, "a price needs a currency of three capital letters")
			}
			c.tags(at, it.Tags)
		}
	}
}

func (c *checker) tags(where string, tags []string) {
	seen := map[string]bool{}
	for _, t := range tags {
		c.unique(where, "tag", t, seen)
	}
}

// group checks a reference to a group. Only filing may name everyone.
func (c *checker) group(where, name string, everyone bool) {
	if name == Everyone {
		if !everyone {
			c.failf(where, "%q cannot be used here: name a declared group", Everyone)
		}
		return
	}
	if _, ok := c.b.Groups[name]; !ok {
		c.failf(where, "unknown group %q", name)
	}
}

// decidingGroup checks a group that approves or stands in: people only, never machines.
func (c *checker) decidingGroup(where, name string) {
	c.group(where, name, false)
	if len(c.b.Groups[name].Sources) > 0 {
		c.failf(where, "group %q has machine sources: no machine may approve", name)
	}
}

// people returns the members of the groups, each once. A machine source is no person.
func (b *Bundle) people(groups ...string) map[string]bool {
	out := map[string]bool{}
	for _, g := range groups {
		for _, m := range b.Groups[g].Members {
			out[strings.ToLower(m)] = true
		}
	}
	return out
}

func (c *checker) requestType(t *RequestType) {
	where := "type " + t.Key
	if t.Kind == "" {
		c.failf(where, "needs a kind (request, incident)")
	}
	c.text(where, "title", t.Title, true)
	c.text(where, "description", t.Description, false)
	c.keywords(where, t.Keywords)
	if t.Category != "" && !c.hasCategory(t.Category) {
		c.failf(where, "types[].category: %q is not a key of categories (%s)", t.Category, c.categoryKeys())
	}
	if len(t.Filing.By) == 0 {
		c.failf(where, "filing.by names nobody")
	}
	for _, g := range t.Filing.By {
		c.group(where+", filing.by", g, true)
	}
	for _, g := range t.Filing.OnBehalf {
		c.group(where+", filing.on_behalf", g, true)
	}
	for _, g := range t.Watchers {
		c.group(where+", watchers", g, false)
	}
	if t.Routing != nil {
		c.group(where+", routing", t.Routing.Group, false)
	}
	if t.Kind == "incident" {
		switch {
		case t.Routing == nil || t.Routing.Group == "":
			c.failf(where, "an incident needs routing.group, the group that handles it")
		case len(c.b.people(t.Routing.Group)) < 2:
			c.failf(where, "handling group %q has fewer than two people", t.Routing.Group)
		}
	}

	fields := map[string]*Field{}
	seen := map[string]bool{}
	for i := range t.Fields {
		f := &t.Fields[i]
		c.unique(where, "field", f.Key, seen)
		fields[f.Key] = f
		c.field(where+", field "+f.Key, f)
	}
	for i := range t.Fields {
		c.files(where+", field "+t.Fields[i].Key, &t.Fields[i], t, fields)
	}
	c.amount(where, t, fields)
	for i, a := range t.Approvals {
		at := fmt.Sprintf("%s, approval %d", where, i+1)
		c.approval(at, a)
		if a.When != nil {
			c.condition(at, *a.When, t, fields)
		}
	}
	c.tasks(where, t, fields)
	c.agents(where, t)
}

func (c *checker) field(where string, f *Field) {
	c.text(where, "label", f.Label, true)
	c.text(where, "help", f.Help, false)
	choice := f.Kind == "choice" || f.Kind == "multi_choice"
	switch {
	case f.Kind == "":
		c.failf(where, "needs a kind")
	case choice && (f.Catalog == "") == (len(f.Options) == 0):
		c.failf(where, "a %s field takes a catalog or options, one of the two", f.Kind)
	case !choice && (f.Catalog != "" || len(f.Options) > 0):
		c.failf(where, "only a choice field takes a catalog or options")
	}
	if f.Catalog != "" {
		if _, ok := c.b.Catalogs[f.Catalog]; !ok {
			c.failf(where, "unknown catalog %q", f.Catalog)
		}
	}
	seen := map[string]bool{}
	for _, o := range f.Options {
		c.unique(where, "option", o.Key, seen)
		c.text(where+", option "+o.Key, "label", o.Label, false)
		c.tags(where+", option "+o.Key, o.Tags)
	}
	if f.MaxLength < 0 || (f.MaxLength != 0 && f.Kind != "text" && f.Kind != "long_text") {
		c.failf(where, "max_length is a positive length of a text field")
	}
	switch {
	case f.Kind == "amount" && !currencyPattern.MatchString(f.Currency):
		c.failf(where, "an amount field needs a currency of three capital letters")
	case f.Kind != "amount" && f.Currency != "":
		c.failf(where, "only an amount field takes a currency")
	}
}

// maxFilesPerField bounds max_files: a ticket holds 25 MiB whatever the fields say.
const maxFilesPerField = 20

// files checks the counts of a file field, and that no other field has any. The conditions of
// min_files_if are read against the fields of the type, as elsewhere.
func (c *checker) files(where string, f *Field, t *RequestType, fields map[string]*Field) {
	if f.Kind != "file" {
		if f.MinFiles != 0 || f.MaxFiles != 0 || len(f.MinFilesIf) > 0 {
			c.failf(where, "min_files, max_files and min_files_if belong to a file field")
		}
		return
	}
	limit := f.MaxFileCount()
	switch {
	case f.MinFiles < 0 || f.MaxFiles < 0:
		c.failf(where, "min_files and max_files cannot be negative")
	case f.MaxFiles > maxFilesPerField:
		c.failf(where, "max_files is at most %d", maxFilesPerField)
	case f.MinFiles > limit:
		c.failf(where, "min_files %d is above max_files %d (max_files is 1 when absent)", f.MinFiles, limit)
	}
	for i, m := range f.MinFilesIf {
		at := fmt.Sprintf("%s, min_files_if %d", where, i+1)
		switch {
		case m.When == nil:
			c.failf(at, "needs a when")
		default:
			c.condition(at, *m.When, t, fields)
		}
		if m.Min < 0 || m.Min > limit {
			c.failf(at, "min is between 0 and max_files (%d)", limit)
		}
	}
}

// amount checks where the amount of a request comes from.
func (c *checker) amount(where string, t *RequestType, fields map[string]*Field) {
	if f, ok := fields[amountKey]; ok && t.AmountFrom != f.Key {
		c.failf(where, "field key %q is reserved for the field amount_from reads", amountKey)
	}
	if t.AmountFrom == "" {
		return
	}
	f, ok := fields[t.AmountFrom]
	if !ok {
		c.failf(where, "amount_from names unknown field %q", t.AmountFrom)
		return
	}
	if !f.Required {
		c.failf(where, "amount_from field %q must be required", f.Key)
	}
	switch {
	case f.Kind == "amount":
	case f.Kind == "choice" && f.Catalog != "":
		currencies := map[string]bool{}
		for _, it := range c.b.Catalogs[f.Catalog] {
			if it.PriceCents == nil {
				c.failf(where, "amount_from reads catalog %q, whose item %q has no price", f.Catalog, it.Key)
				continue
			}
			currencies[it.Currency] = true
		}
		if len(currencies) > 1 {
			c.failf(where, "amount_from reads catalog %q, whose prices are in several currencies", f.Catalog)
		}
	default:
		c.failf(where, "amount_from wants an amount field or a choice in a catalog, %q is neither", f.Key)
	}
}

func (c *checker) approval(where string, a Approval) {
	if a.Stage < 1 {
		c.failf(where, "stage starts at 1")
	}
	if a.DueDays < 0 {
		c.failf(where, "due_days cannot be negative")
	}
	if a.OnTimeout != "" && a.DueDays == 0 {
		c.failf(where, "on_timeout needs due_days")
	}
	if a.Group == "" {
		c.failf(where, "needs a group")
		return
	}
	c.decidingGroup(where, a.Group)
	seen := map[string]bool{a.Group: true}
	for _, g := range a.Fallback {
		c.decidingGroup(where+", fallback", g)
		if seen[g] {
			c.failf(where, "group %q is named twice", g)
		}
		seen[g] = true
	}
	if len(c.b.people(slices.Collect(maps.Keys(seen))...)) < 2 {
		c.failf(where, "group %q and its fallbacks hold fewer than two people", a.Group)
	}
}

func (c *checker) tasks(where string, t *RequestType, fields map[string]*Field) {
	seen := map[string]bool{}
	for _, task := range t.Tasks {
		c.unique(where, "task", task.Key, seen)
		at := where + ", task " + task.Key
		c.text(at, "label", task.Label, false)
		if task.Group == "" {
			c.failf(at, "needs a group, who does it or follows it up")
		} else {
			c.group(at, task.Group, false)
		}
		switch task.Kind {
		case "internal":
			if task.Provider != "" || task.Send != "" {
				c.failf(at, "an internal task takes no provider and no send")
			}
		case "external":
			if _, ok := c.b.Providers[task.Provider]; !ok {
				c.failf(at, "unknown provider %q", task.Provider)
			}
			if task.Send == "" {
				c.failf(at, "an external task needs send (on_click, on_filing)")
			}
			if task.Send == "on_filing" && len(t.Approvals) > 0 {
				c.failf(at, "send: on_filing would leave before the approvals")
			}
		default:
			c.failf(at, "needs a kind (internal, external)")
		}
		if task.RemindAfterDays < 0 {
			c.failf(at, "remind_after_days cannot be negative")
		}
		if task.When != nil {
			c.condition(at, *task.When, t, fields)
		}
	}
}

// condition checks that a condition reads a field of the type, with values it can hold.
func (c *checker) condition(where string, cond Condition, t *RequestType, fields map[string]*Field) {
	if cond.Op == OpAll || cond.Op == OpAny {
		for _, s := range cond.Sub {
			c.condition(where, s, t, fields)
		}
		return
	}
	f, ok := fields[cond.Field]
	if cond.Field == amountKey && t.AmountFrom != "" {
		// The amount is a number whatever it is read from.
		f, ok = &Field{Key: amountKey, Kind: "amount", Required: true}, true
	}
	if !ok {
		c.failf(where, "condition on unknown field %q", cond.Field)
		return
	}
	switch cond.Op {
	case OpPresent:
	case OpHasTag:
		tag, _ := cond.value().(string)
		if f.Kind != "choice" && f.Kind != "multi_choice" {
			c.failf(where, "has_tag reads a choice field, %q is not one", f.Key)
		} else if !slices.ContainsFunc(c.b.choices(f), func(ch choice) bool { return slices.Contains(ch.tags, tag) }) {
			c.failf(where, "no choice of field %q carries the tag %q", f.Key, tag)
		}
	case OpEquals, OpIn, OpNotIn:
		for _, v := range cond.Values {
			if !c.b.holdsValue(f, v) {
				c.failf(where, "field %q (%s) never has the value %#v", f.Key, f.Kind, v)
			}
		}
	default:
		switch {
		case f.Kind != "number" && f.Kind != "amount":
			c.failf(where, "%s compares a number or an amount, %q is neither", cond.Op, f.Key)
		case !f.Required:
			c.failf(where, "%s compares field %q, which is not required", cond.Op, f.Key)
		}
		if cond.Number < -maxSafe || cond.Number > maxSafe {
			c.failf(where, "%s: the bound is out of range", cond.Op)
		}
	}
}

// choice is one answer of a choice field, with its tags and price.
type choice struct {
	key   string
	tags  []string
	price *int64
}

func (b *Bundle) choices(f *Field) []choice {
	var out []choice
	for _, o := range f.Options {
		out = append(out, choice{key: o.Key, tags: o.Tags})
	}
	for _, it := range b.Catalogs[f.Catalog] {
		out = append(out, choice{key: it.Key, tags: it.Tags, price: it.PriceCents})
	}
	return out
}

// holdsValue says whether a field can be answered with a value.
func (b *Bundle) holdsValue(f *Field, v any) bool {
	switch x := v.(type) {
	case bool:
		return f.Kind == "boolean"
	case int64:
		return (f.Kind == "number" || f.Kind == "amount") && x >= -maxSafe && x <= maxSafe
	case string:
		switch f.Kind {
		case "text", "long_text":
			return true
		case "date":
			_, err := time.Parse(time.DateOnly, x)
			return err == nil
		case "choice", "multi_choice":
			return slices.ContainsFunc(b.choices(f), func(ch choice) bool { return ch.key == x })
		}
	}
	return false
}
