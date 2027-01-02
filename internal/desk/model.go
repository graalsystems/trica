// Package desk is the service desk: a module of trica, off unless configured. This part
// holds the definitions, the strictly read YAML files that say who the groups and providers
// are, what the catalogs offer and which request types exist (ADR 0076).
package desk

// Format and Version identify a definitions file. Another value is refused.
const (
	Format  = "trica-desk"
	Version = 1
)

// Everyone is the reserved group word: any caller of the desk. It is never declared.
const Everyone = "everyone"

// Text is a label in several languages, keyed by language code.
type Text map[string]string

// Bundle is the merge of the files of a definitions directory.
type Bundle struct {
	// Revision orders the bundles: only a higher one replaces the one in force.
	Revision  int
	Groups    map[string]Group
	Providers map[string]Provider
	Catalogs  map[string][]Item
	// Categories group the request types on the home of the portal, in display order.
	Categories []Category
	Types      []RequestType
	// Digests fingerprints what the files say, entry by entry ("types/<key>",
	// "groups/<name>"...), whatever the order of the keys and the comments.
	Digests map[string]string
}

// File is one definitions file. Any section may be absent; the revision is declared by
// exactly one file of a directory.
type File struct {
	Format    string              `yaml:"format"`
	Version   int                 `yaml:"version"`
	Revision  int                 `yaml:"revision"`
	Groups    map[string]Group    `yaml:"groups"`
	Providers map[string]Provider `yaml:"providers"`
	Catalogs  map[string][]Item   `yaml:"catalogs"`
	// Categories are in display order; the files of a directory add theirs in file-name order.
	Categories []Category    `yaml:"categories"`
	Types      []RequestType `yaml:"types"`
}

// Category is a titled group of request types on the home of the portal. Icon is a name of
// CategoryIcons.
type Category struct {
	Key         string `yaml:"key"`
	Title       Text   `yaml:"title"`
	Description Text   `yaml:"description"`
	Icon        string `yaml:"icon"`
}

// Keywords are words that lead to a type, by language, besides its title and description.
type Keywords map[string][]string

// CategoryIcons is the closed list of icons a category may name. The UI ships one drawing
// for each (web/src/desk/categoryIcons.tsx); a Go test fails when the lists diverge.
var CategoryIcons = []string{
	"laptop", "key", "shield", "users", "building", "wallet", "cart", "wrench",
	"alert", "cloud", "document", "briefcase", "mail", "phone", "question", "star",
}

// Group is a set of people, by e-mail.
type Group struct {
	Label   Text     `yaml:"label"`
	Members []string `yaml:"members"`
	Sources []string `yaml:"sources"`
}

// Provider is an outside party a task can be handed to.
type Provider struct {
	Label Text `yaml:"label"`
	// Adapter is "manual" (a text to paste, a reference to type back) or "glpi".
	Adapter      string `yaml:"adapter"`
	URL          string `yaml:"url"`
	NewTicketURL string `yaml:"new_ticket_url"`
	LinkTemplate string `yaml:"link_template"`
	RefPattern   string `yaml:"ref_pattern"`
}

// Item is one line of a catalog. The price is in cents, without tax.
type Item struct {
	Key        string   `yaml:"key"`
	Label      Text     `yaml:"label"`
	PriceCents *int64   `yaml:"price_cents"`
	Currency   string   `yaml:"currency"`
	Tags       []string `yaml:"tags"`
}

// RequestType is a kind of thing that can be asked for.
type RequestType struct {
	Key         string `yaml:"key"`
	Kind        string `yaml:"kind"`
	Title       Text   `yaml:"title"`
	Description Text   `yaml:"description"`
	// Category is the key of a Bundle category; empty puts the type in the last group.
	Category string   `yaml:"category"`
	Keywords Keywords `yaml:"keywords"`
	// General marks the request type the portal proposes when a search finds nothing; at
	// most one type has it.
	General bool   `yaml:"general"`
	Filing  Filing `yaml:"filing"`
	// Fields are the form, in order.
	Fields []Field `yaml:"fields"`
	// AmountFrom names the field the amount of a request is read from.
	AmountFrom string     `yaml:"amount_from"`
	Approvals  []Approval `yaml:"approvals"`
	Tasks      []Task     `yaml:"tasks"`
	// Watchers are groups that see every ticket of the type.
	Watchers     []string   `yaml:"watchers"`
	Routing      *Routing   `yaml:"routing"`
	Restricted   bool       `yaml:"restricted"`
	RestrictedTo string     `yaml:"restricted_to"`
	SLA          *SLA       `yaml:"sla"`
	Agents       *Agents    `yaml:"agents"`
	Retention    *Retention `yaml:"retention"`
}

// Filing says who may file a type, and who may file it for somebody else.
type Filing struct {
	By       []string `yaml:"by"`
	OnBehalf []string `yaml:"on_behalf"`
}

// Field is one question of a form.
type Field struct {
	Key      string `yaml:"key"`
	Kind     string `yaml:"kind"`
	Label    Text   `yaml:"label"`
	Help     Text   `yaml:"help"`
	Required bool   `yaml:"required"`
	// Catalog or Options give the choices of a choice field.
	Catalog string   `yaml:"catalog"`
	Options []Option `yaml:"options"`
	// ShareWithProvider puts the answer in what is handed to a provider.
	ShareWithProvider bool          `yaml:"share_with_provider"`
	MaxLength         int           `yaml:"max_length"`
	Currency          string        `yaml:"currency"`
	MinFiles          int           `yaml:"min_files"`
	MaxFiles          int           `yaml:"max_files"`
	MinFilesIf        []MinFilesIf  `yaml:"min_files_if"`
	Source            string        `yaml:"source"`
	Filter            *ObjectFilter `yaml:"filter"`
}

// Option is one choice written in the field itself: its key alone, or a mapping.
type Option struct {
	Key   string   `yaml:"key"`
	Label Text     `yaml:"label"`
	Tags  []string `yaml:"tags"`
	// Days is the duration the choice stands for.
	Days int `yaml:"days"`
}

// MinFilesIf raises the number of files a file field asks for when a condition holds.
type MinFilesIf struct {
	When *Condition `yaml:"when"`
	Min  int        `yaml:"min"`
}

// ObjectFilter narrows the inventory objects an object field offers.
type ObjectFilter struct {
	Hosting string `yaml:"hosting"`
}

// Approval is one line of the approval plan. Lines of one stage run side by side, a higher
// stage runs after. Fallback lists, in order, the groups that decide when nobody in Group
// may.
type Approval struct {
	Stage     int        `yaml:"stage"`
	Group     string     `yaml:"group"`
	When      *Condition `yaml:"when"`
	Fallback  []string   `yaml:"fallback"`
	DueDays   int        `yaml:"due_days"`
	OnTimeout string     `yaml:"on_timeout"`
}

// Task is work to do once the approvals are closed, by a group or a provider.
type Task struct {
	Key      string `yaml:"key"`
	Kind     string `yaml:"kind"`
	Label    Text   `yaml:"label"`
	Group    string `yaml:"group"`
	Provider string `yaml:"provider"`
	// Send says when an external task leaves for its provider.
	Send            string     `yaml:"send"`
	When            *Condition `yaml:"when"`
	RemindAfterDays int        `yaml:"remind_after_days"`
	// AfterDaysOf names a choice field whose days delay the task.
	AfterDaysOf string `yaml:"after_days_of"`
}

// Routing says who handles the tickets of a type.
type Routing struct {
	Group           string `yaml:"group"`
	FromObjectOwner string `yaml:"from_object_owner"`
}

// SLA holds the two deadlines of a type.
type SLA struct {
	RespondHours int `yaml:"respond_hours"`
	ResolveDays  int `yaml:"resolve_days"`
}

// Agents says what a software agent may do on a type.
type Agents struct {
	Mode       string   `yaml:"mode"`
	Groups     []string `yaml:"groups"`
	MayResolve bool     `yaml:"may_resolve"`
}

// What software agents may do on a type (Agents.Mode): nothing, read it and write internal
// notes, or also act on it.
const (
	AgentsNone     = "none"
	AgentsAnalysis = "analysis"
	AgentsAct      = "act"
)

// AgentMode is what software agents may do on the type: nothing unless it says so.
func (t *RequestType) AgentMode() string {
	if t.Agents == nil || t.Restricted || t.Agents.Mode == "" {
		return AgentsNone
	}
	return t.Agents.Mode
}

// Retention says how long a closed ticket keeps its text.
type Retention struct {
	KeepDays int `yaml:"keep_days"`
}

// MaxFileCount is how many files a file field takes: max_files, or one when it says none.
func (f *Field) MaxFileCount() int {
	if f.MaxFiles <= 0 {
		return 1
	}
	return f.MaxFiles
}

// MinFileCount is how many files a file field asks for, given the answers: the largest of
// min_files, one when the field is required, and the min of each min_files_if whose condition
// holds.
func (f *Field) MinFileCount(a Answers) int {
	n := f.MinFiles
	if f.Required {
		n = max(n, 1)
	}
	for _, m := range f.MinFilesIf {
		if m.When != nil && m.When.Holds(a) {
			n = max(n, m.Min)
		}
	}
	return n
}
