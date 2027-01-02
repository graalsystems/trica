package desk

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestExamplesAreValid(t *testing.T) {
	b, _, err := ReadPath("../../docs/examples/desk")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
}

// sound is a small bundle that validates; each refusal changes one thing in it.
const sound = `format: trica-desk
version: 1
revision: 1
groups:
  buyers: {label: {en: Buyers}, members: [ann@example.com, bob@example.com]}
  leads: {label: {en: Leads}, members: [carl@example.com, dina@example.com]}
  solo: {label: {en: Solo}, members: [erin@example.com]}
providers:
  it: {label: {en: IT}, adapter: manual}
catalogs:
  devices:
    - {key: laptop, label: {en: Laptop}, price_cents: 140000, currency: EUR}
    - {key: screen, label: {en: Screen}, price_cents: 30000, currency: EUR, tags: [technical]}
types:
  - key: hardware
    kind: request
    title: {en: Hardware}
    filing: {by: [everyone], on_behalf: [buyers]}
    fields:
      - {key: item, kind: choice, catalog: devices, required: true, label: {en: Item}}
      - {key: entity, kind: choice, options: [fr, de], required: true, label: {en: Entity}}
      - {key: note, kind: text, label: {en: Note}}
      - {key: count, kind: number, label: {en: Count}}
    amount_from: item
    approvals:
      - {stage: 1, group: buyers, when: {lt: {amount: 50000}}, fallback: [leads]}
      - {stage: 1, group: buyers, when: {gte: {amount: 50000}}, fallback: [leads]}
      - {stage: 2, group: leads, when: {has_tag: {item: technical}}}
    tasks:
      - {key: order, kind: external, provider: it, send: on_click, group: buyers, when: {equals: {entity: fr}}}
      - {key: record, kind: internal, group: buyers, when: {present: note}}
  - key: outage
    kind: incident
    title: {en: Outage}
    filing: {by: [everyone]}
    routing: {group: leads}
`

func validate(t *testing.T, doc string) error {
	t.Helper()
	f, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	b, err := merge([]*File{f}, []string{"a.yaml"})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	return b.Validate()
}

func TestValidateRefuses(t *testing.T) {
	if err := validate(t, sound); err != nil {
		t.Fatalf("the base bundle is refused: %v", err)
	}
	const (
		line1 = "- {stage: 1, group: buyers, when: {lt: {amount: 50000}}, fallback: [leads]}"
		line2 = "- {stage: 1, group: buyers, when: {gte: {amount: 50000}}, fallback: [leads]}"
		line3 = "- {stage: 2, group: leads, when: {has_tag: {item: technical}}}"
		order = "when: {equals: {entity: fr}}"
	)
	for name, c := range map[string]struct{ old, new, want string }{
		// groups
		"reserved group":   {"  solo:", "  everyone:", "reserved"},
		"group name":       {"  solo:", "  Solo:", "group Solo: a name is"},
		"group label":      {"label: {en: Solo}", "label: {fr: Seul}", "group solo: label needs an English text"},
		"language code":    {"label: {en: Solo}", "label: {en: Solo, french: Seul}", "two-letter language code"},
		"empty group":      {"members: [erin@example.com]", "members: []", "group solo: has no member"},
		"not an e-mail":    {"[erin@example.com]", "[erin]", "not an e-mail address"},
		"member twice":     {"[erin@example.com]", "[erin@example.com, Erin@example.com]", "listed twice"},
		"provider label":   {"it: {label: {en: IT}, adapter: manual}", "it: {adapter: manual}", "provider it: label needs"},
		"provider adapter": {"adapter: manual", "url: https://a.example", "needs an adapter"},
		"glpi url":         {"adapter: manual", "adapter: glpi", "needs a url"},
		"bad url":          {"adapter: manual", "adapter: manual, new_ticket_url: helpdesk", "not an http(s) URL"},
		"link template":    {"adapter: manual", "adapter: manual, link_template: 'https://a.example/t'", "needs {ref}"},
		"ref pattern":      {"adapter: manual", "adapter: manual, ref_pattern: '['", "ref_pattern"},
		// catalogs
		"duplicate item":     {"key: screen,", "key: laptop,", `item key "laptop" is declared twice`},
		"item label":         {"label: {en: Screen}, ", "", "item screen: label needs"},
		"item without price": {"price_cents: 30000, currency: EUR, ", "", `item "screen" has no price`},
		"price no currency":  {"price_cents: 30000, currency: EUR, ", "price_cents: 30000, ", "needs a currency"},
		"negative price":     {"price_cents: 30000", "price_cents: -1", "out of range"},
		"two currencies":     {"price_cents: 30000, currency: EUR", "price_cents: 30000, currency: CHF", "several currencies"},
		// types
		"duplicate type":     {"key: outage", "key: hardware", `type key "hardware" is declared twice`},
		"no type key":        {"- key: outage", "- key: ''", "a type has no key"},
		"no title":           {"title: {en: Outage}", "description: {en: Outage}", "type outage: title needs"},
		"nobody files":       {"filing: {by: [everyone]}\n", "filing: {by: []}\n", "filing.by names nobody"},
		"unknown filer":      {"on_behalf: [buyers]", "on_behalf: [ghosts]", `unknown group "ghosts"`},
		"unknown watcher":    {"    amount_from: item\n", "    amount_from: item\n    watchers: [ghosts]\n", `watchers: unknown group "ghosts"`},
		"incident unrouted":  {"routing: {group: leads}", "watchers: [leads]", "needs routing.group"},
		"one handler":        {"routing: {group: leads}", "routing: {group: solo}", "fewer than two people"},
		"everyone handles":   {"routing: {group: leads}", "routing: {group: everyone}", `"everyone" cannot be used here`},
		"duplicate field":    {"key: note,", "key: entity,", `field key "entity" is declared twice`},
		"field label":        {", label: {en: Note}", "", "field note: label needs"},
		"field kind":         {"kind: text, ", "", "field note: needs a kind"},
		"choice of nothing":  {"options: [fr, de], ", "", "a catalog or options"},
		"options on text":    {"kind: text,", "kind: text, options: [a],", "only a choice field"},
		"unknown catalog":    {"catalog: devices", "catalog: gadgets", `unknown catalog "gadgets"`},
		"duplicate option":   {"[fr, de]", "[fr, fr]", `option key "fr" is declared twice`},
		"max length":         {"kind: number,", "kind: number, max_length: 3,", "max_length"},
		"currency elsewhere": {"kind: text,", "kind: text, currency: EUR,", "only an amount field"},
		"reserved amount":    {"key: count,", "key: amount,", "is reserved"},
		// amount
		"unknown amount_from": {"amount_from: item", "amount_from: price", `unknown field "price"`},
		"optional amount":     {"catalog: devices, required: true", "catalog: devices", "must be required"},
		"amount from text":    {"amount_from: item", "amount_from: note", "is neither"},
		// approvals
		"stage zero":       {line3, "- {stage: 0, group: leads}", "stage starts at 1"},
		"no group":         {line3, "- {stage: 2}", "needs a group"},
		"unknown approver": {line3, "- {stage: 2, group: ghosts}", `unknown group "ghosts"`},
		"unknown fallback": {line3, "- {stage: 2, group: leads, fallback: [ghosts]}", `unknown group "ghosts"`},
		"named twice":      {line3, "- {stage: 2, group: leads, fallback: [leads]}", "named twice"},
		"one person":       {line3, "- {stage: 2, group: solo}", "fewer than two people"},
		"timeout no due":   {line3, "- {stage: 2, group: leads, on_timeout: reject}", "needs due_days"},
		"amount uncovered": {line2 + "\n      " + line3, line3, "no approval line covers"},
		"gap hidden": {line2 + "\n      " + line3, "- {stage: 1, group: buyers, when: {gt: {amount: 50000}}, fallback: [leads]}\n      - {stage: 2, group: leads}",
			"no approval line covers amount 50000"},
		"nothing above hidden": {line2 + "\n      " + line3, "- {stage: 2, group: leads}", "no approval line covers amount 50000"},
		"never applies":        {line3, "- {stage: 2, group: leads, when: {all: [{lt: {amount: 5}}, {gt: {amount: 10}}]}}", "approval 3 never applies"},
		"other answer uncovered": {line1 + "\n      " + line2 + "\n      " + line3,
			"- {stage: 1, group: buyers, when: {equals: {entity: fr}}, fallback: [leads]}", "entity de"},
		// deciders
		"requester and filer": {line1, "- {stage: 1, group: buyers, when: {lt: {amount: 50000}}}", "request of bob@example.com filed by ann@example.com"},
		"one person per ticket": {line3, "- {stage: 2, group: buyers, when: {has_tag: {item: technical}}}",
			"approval 3 (group buyers) can be left with nobody to decide it"},
		// conditions and tasks
		"unknown condition field": {order, "when: {equals: {country: fr}}", `unknown field "country"`},
		"unknown option value":    {order, "when: {equals: {entity: es}}", `never has the value "es"`},
		"unknown item value":      {order, "when: {in: {item: [laptop, phone]}}", `never has the value "phone"`},
		"wrong value type":        {order, "when: {equals: {entity: 3}}", "never has the value"},
		"unknown tag":             {"{item: technical}", "{item: technicle}", `carries the tag "technicle"`},
		"tag of a text":           {order, "when: {has_tag: {note: x}}", "reads a choice field"},
		"compare optional":        {order, "when: {gt: {count: 1}}", "is not required"},
		"compare a choice":        {order, "when: {gt: {entity: 1}}", "is neither"},
		"inside any":              {order, "when: {any: [{present: ghost}]}", `unknown field "ghost"`},
		"duplicate task":          {"key: record,", "key: order,", `task key "order" is declared twice`},
		"task without group":      {"group: buyers, when: {present: note}", "when: {present: note}", "needs a group"},
		"task kind":               {"kind: internal, ", "", "needs a kind (internal, external)"},
		"internal provider":       {"kind: internal,", "kind: internal, provider: it,", "takes no provider"},
		"unknown provider":        {"provider: it,", "provider: acme,", `unknown provider "acme"`},
		"external unsent":         {"send: on_click, ", "", "needs send"},
		"sent before approval":    {"send: on_click", "send: on_filing", "before the approvals"},
		"negative reminder":       {"kind: internal,", "kind: internal, remind_after_days: -1,", "cannot be negative"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(sound, c.old) {
				t.Fatalf("%q is not in the base bundle", c.old)
			}
			err := validate(t, strings.Replace(sound, c.old, c.new, 1))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
}

func TestValidateAccepts(t *testing.T) {
	const (
		line3  = "- {stage: 2, group: leads, when: {has_tag: {item: technical}}}"
		extras = "      - {key: extras, kind: multi_choice, options: [dock, bag, mouse], label: {en: Extras}}\n      - {key: note,"
		third  = line3 + "\n      - {stage: 3, group: buyers, fallback: [leads, solo], when: "
	)
	for name, when := range map[string]string{
		// An extra line above a higher threshold leaves no gap.
		"a higher threshold": "{gte: {amount: 100000}}}",
		"a multiple choice":  "{in: {extras: [dock, bag]}}}",
	} {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(sound, line3, third+when, 1)
			doc = strings.Replace(doc, "      - {key: note,", extras, 1)
			if err := validate(t, doc); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := validate(t, header+"revision: 1\n"); err == nil || !strings.Contains(err.Error(), "no request type") {
		t.Fatalf("an empty bundle: %v", err)
	}
}

// Sources are refused by the parser in this release; the rule they will meet holds already.
func TestMachinesDoNotApprove(t *testing.T) {
	f, err := Parse([]byte(sound))
	if err != nil {
		t.Fatal(err)
	}
	b, err := merge([]*File{f}, []string{"a.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	g := b.Groups["leads"]
	g.Sources = []string{"agent:clerk"}
	b.Groups["leads"] = g
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "no machine may approve") {
		t.Fatalf("error %v", err)
	}
}

// The vectors are shared with the browser's evaluator (web/src/desk/conditions.test.ts).
func TestConditionVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name      string              `json:"name"`
		Condition json.RawMessage     `json:"condition"`
		Values    map[string]any      `json:"values"`
		Tags      map[string][]string `json:"tags"`
		Want      bool                `json:"want"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	ops := map[Operator]bool{}
	for _, v := range vectors {
		var c Condition
		// JSON is YAML: the vectors are read by the parser of the definitions.
		if err := yaml.Unmarshal(v.Condition, &c); err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		ops[c.Op] = true
		if got := c.Holds(Answers{Values: v.Values, Tags: v.Tags}); got != v.Want {
			t.Errorf("%s: %v, want %v", v.Name, got, v.Want)
		}
		out, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		var back Condition
		if err := yaml.Unmarshal(out, &back); err != nil || !reflect.DeepEqual(back, c) {
			t.Errorf("%s: %s does not read back: %v", v.Name, out, err)
		}
	}
	for _, o := range operators {
		if !ops[o] {
			t.Errorf("no vector for %s", o)
		}
	}
}

// withCategories is the sound bundle with two categories and a type in each.
func withCategories() string {
	doc := strings.Replace(sound, "types:\n", "categories:\n  - {key: hw, title: {en: Hardware}, description: {en: Devices}, icon: laptop}\n  - {key: help, title: {en: Help}, icon: question}\ntypes:\n", 1)
	doc = strings.Replace(doc, "    kind: request\n", "    kind: request\n    category: hw\n    keywords: {en: [laptop, pc], fr: [ordinateur]}\n", 1)
	return strings.Replace(doc, "    kind: incident\n", "    kind: incident\n    category: help\n    general: true\n", 1)
}

func TestValidateCategories(t *testing.T) {
	if err := validate(t, withCategories()); err != nil {
		t.Fatalf("a bundle with categories is refused: %v", err)
	}
	if err := validate(t, sound); err != nil {
		t.Fatalf("a bundle without categories is refused: %v", err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"unknown category":  {"category: hw", "category: nope", `types[].category: "nope" is not a key of categories (one of hw, help)`},
		"unknown icon":      {"icon: laptop", "icon: nope", `categories[].icon: "nope" is not one of laptop, key`},
		"duplicate key":     {"key: help,", "key: hw,", `category key "hw" is declared twice`},
		"empty key":         {"key: help,", "key: '',", "a category has no key"},
		"category title":    {"title: {en: Help}", "title: {fr: Aide}", "category help: title needs an English text"},
		"two general types": {"    category: hw\n", "    category: hw\n    general: true\n", `"hardware" is already the general type`},
		"empty keyword":     {"fr: [ordinateur]", "fr: ['']", "types[].keywords.fr: a keyword is empty"},
		"keyword language":  {"fr: [ordinateur]", "french: [ordinateur]", "types[].keywords"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(withCategories(), c.old, c.new, 1)
			if doc == withCategories() {
				t.Fatalf("%q is not in the document", c.old)
			}
			if err := validate(t, doc); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want %q", err, c.want)
			}
		})
	}
	// A type naming a category when none is declared is refused too.
	doc := strings.Replace(sound, "    kind: request\n", "    kind: request\n    category: hw\n", 1)
	if err := validate(t, doc); err == nil || !strings.Contains(err.Error(), "none is declared") {
		t.Errorf("a category with no list: %v", err)
	}
}

// The icons a category may name are the ones the UI draws: one list, written in
// web/src/desk/categoryIcons.tsx and here, and this test is what keeps them equal.
func TestCategoryIconsAreTheOnesTheUIShips(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/desk/categoryIcons.tsx")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`CATEGORY_ICON_NAMES = \[([^\]]*)\]`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("categoryIcons.tsx declares no CATEGORY_ICON_NAMES")
	}
	var ui []string
	for _, q := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(m[1], -1) {
		ui = append(ui, string(q[1]))
	}
	if !reflect.DeepEqual(ui, CategoryIcons) {
		t.Errorf("the UI draws %v, the definitions accept %v", ui, CategoryIcons)
	}
}

// A file field and its counts (SUPPORT-7): what is accepted, and what is refused with where.
func TestValidateFileFields(t *testing.T) {
	const note = "- {key: note, kind: text, label: {en: Note}}"
	with := func(field string) string { return strings.Replace(sound, note, field, 1) }
	for name, field := range map[string]string{
		"a file field":       "- {key: note, kind: file, label: {en: Note}}",
		"counts":             "- {key: note, kind: file, min_files: 1, max_files: 3, label: {en: Note}}",
		"conditional":        "- {key: note, kind: file, max_files: 2, min_files_if: [{when: {equals: {entity: fr}}, min: 2}], label: {en: Note}}",
		"compound condition": "- {key: note, kind: file, max_files: 2, min_files_if: [{when: {all: [{equals: {entity: fr}}, {present: count}]}, min: 2}], label: {en: Note}}",
	} {
		if err := validate(t, with(field)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]struct{ field, want string }{
		"min above max":       {"- {key: note, kind: file, min_files: 3, max_files: 2, label: {en: Note}}", "min_files 3 is above max_files 2"},
		"min above default":   {"- {key: note, kind: file, min_files: 2, label: {en: Note}}", "min_files 2 is above max_files 1"},
		"negative min":        {"- {key: note, kind: file, min_files: -1, label: {en: Note}}", "cannot be negative"},
		"negative max":        {"- {key: note, kind: file, max_files: -1, label: {en: Note}}", "cannot be negative"},
		"too many":            {"- {key: note, kind: file, max_files: 21, label: {en: Note}}", "max_files is at most 20"},
		"min_files on text":   {"- {key: note, kind: text, min_files: 1, label: {en: Note}}", "belong to a file field"},
		"max_files on text":   {"- {key: note, kind: text, max_files: 1, label: {en: Note}}", "belong to a file field"},
		"min_files_if text":   {"- {key: note, kind: text, min_files_if: [{when: {present: count}, min: 1}], label: {en: Note}}", "belong to a file field"},
		"unknown field":       {"- {key: note, kind: file, min_files_if: [{when: {present: ghost}, min: 1}], label: {en: Note}}", `unknown field "ghost"`},
		"conditional too big": {"- {key: note, kind: file, min_files_if: [{when: {equals: {entity: fr}}, min: 2}], label: {en: Note}}", "min is between 0 and max_files (1)"},
		"no condition":        {"- {key: note, kind: file, min_files_if: [{min: 1}], label: {en: Note}}", "needs a when"},
	} {
		err := validate(t, with(c.field))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}
