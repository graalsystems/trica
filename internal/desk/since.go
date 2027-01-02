package desk

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The releases of trica that serve parts of the format. A story that starts serving a key
// moves supported, or the key's entry, forward.
const (
	rel020 = "0.2.0"
	rel023 = "0.2.3"
	// relObject serves the object field: a device of the inventory chosen from the ones
	// the person the request is for uses (ADR 0086).
	relObject = "0.2.4"
	rel030    = "0.3.0"
	rel040    = "0.4.0"
	// relLater is planned for no release yet.
	relLater = "later"
)

// served lists the releases whose keys this build accepts.
var served = []string{rel020, rel023, relObject}

// rule describes one key of the grammar: the release that serves it, and the closed set of
// its values when it has one, each with the release that serves it.
type rule struct {
	since  string
	values map[string]string
	// leaf marks a value whose inside is not keys of the grammar: a label by language,
	// or a condition, which has its own closed language.
	leaf bool
}

func key(since string) rule { return rule{since: since} }

func leaf(since string) rule { return rule{since: since, leaf: true} }

func enum(since string, values map[string]string) rule { return rule{since: since, values: values} }

// grammar is every key of format version 1, by path: "[]" is a list item, "*" a name the
// author chooses. A test checks that it matches the Go structures, key for key.
var grammar = map[string]rule{
	"format":    key(rel020),
	"version":   key(rel020),
	"revision":  key(rel020),
	"groups":    key(rel020),
	"providers": key(rel020),
	"catalogs":  key(rel020),
	"types":     key(rel020),

	"categories": key(rel023),

	"categories[].key":         key(rel023),
	"categories[].title":       leaf(rel023),
	"categories[].description": leaf(rel023),
	"categories[].icon":        key(rel023),

	"groups.*.label":   leaf(rel020),
	"groups.*.members": key(rel020),
	"groups.*.sources": key(rel020),

	"providers.*.label":          leaf(rel020),
	"providers.*.adapter":        enum(rel020, map[string]string{"manual": rel020, "glpi": rel020}),
	"providers.*.url":            key(rel020),
	"providers.*.new_ticket_url": key(rel020),
	"providers.*.link_template":  key(rel020),
	"providers.*.ref_pattern":    key(rel020),

	"catalogs.*[].key":         key(rel020),
	"catalogs.*[].label":       leaf(rel020),
	"catalogs.*[].price_cents": key(rel020),
	"catalogs.*[].currency":    key(rel020),
	"catalogs.*[].tags":        key(rel020),

	"types[].key":           key(rel020),
	"types[].kind":          enum(rel020, map[string]string{"request": rel020, "incident": rel020}),
	"types[].title":         leaf(rel020),
	"types[].description":   leaf(rel020),
	"types[].category":      key(rel023),
	"types[].keywords":      leaf(rel023),
	"types[].general":       key(rel023),
	"types[].filing":        key(rel020),
	"types[].fields":        key(rel020),
	"types[].amount_from":   key(rel020),
	"types[].approvals":     key(rel020),
	"types[].tasks":         key(rel020),
	"types[].watchers":      key(rel020),
	"types[].routing":       key(rel020),
	"types[].restricted":    key(rel040),
	"types[].restricted_to": key(rel040),
	"types[].sla":           key(rel040),
	"types[].agents":        key(rel020),
	"types[].retention":     key(rel030),

	"types[].filing.by":        key(rel020),
	"types[].filing.on_behalf": key(rel020),

	"types[].fields[].key": key(rel020),
	"types[].fields[].kind": enum(rel020, map[string]string{
		"text": rel020, "long_text": rel020, "choice": rel020, "multi_choice": rel020,
		"number": rel020, "amount": rel020, "date": rel020, "boolean": rel020,
		"file": rel030, "object": relObject,
	}),
	"types[].fields[].label":               leaf(rel020),
	"types[].fields[].help":                leaf(rel020),
	"types[].fields[].required":            key(rel020),
	"types[].fields[].catalog":             key(rel020),
	"types[].fields[].options":             key(rel020),
	"types[].fields[].share_with_provider": key(rel020),
	"types[].fields[].max_length":          key(rel020),
	"types[].fields[].currency":            key(rel020),
	"types[].fields[].min_files":           key(rel030),
	"types[].fields[].max_files":           key(rel030),
	"types[].fields[].min_files_if":        key(rel030),
	"types[].fields[].source":              enum(relObject, map[string]string{SourceRequesterDevices: relObject}),
	"types[].fields[].filter":              key(rel040),

	"types[].fields[].options[].key":       key(rel020),
	"types[].fields[].options[].label":     leaf(rel020),
	"types[].fields[].options[].tags":      key(rel020),
	"types[].fields[].options[].days":      key(rel040),
	"types[].fields[].min_files_if[].when": leaf(rel030),
	"types[].fields[].min_files_if[].min":  key(rel030),
	"types[].fields[].filter.hosting":      key(rel040),
	"types[].approvals[].stage":            key(rel020),
	"types[].approvals[].group":            key(rel020),
	"types[].approvals[].when":             leaf(rel020),
	"types[].approvals[].fallback":         key(rel020),
	"types[].approvals[].due_days":         key(rel020),
	"types[].approvals[].on_timeout":       enum(rel020, map[string]string{"escalate": rel020, "reject": rel020, "wait": rel020}),
	"types[].tasks[].key":                  key(rel020),
	"types[].tasks[].kind":                 enum(rel020, map[string]string{"internal": rel020, "external": rel020}),
	"types[].tasks[].label":                leaf(rel020),
	"types[].tasks[].group":                key(rel020),
	"types[].tasks[].provider":             key(rel020),
	"types[].tasks[].send":                 enum(rel020, map[string]string{"on_click": rel020, "on_filing": rel020, "after_approval": relLater}),
	"types[].tasks[].when":                 leaf(rel020),
	"types[].tasks[].remind_after_days":    key(rel020),
	"types[].tasks[].after_days_of":        key(rel040),
	"types[].routing.group":                key(rel020),
	"types[].routing.from_object_owner":    key(rel040),
	"types[].sla.respond_hours":            key(rel040),
	"types[].sla.resolve_days":             key(rel040),
	"types[].agents.mode":                  enum(rel020, map[string]string{"none": rel020, "analysis": rel020, "act": rel020}),
	"types[].agents.groups":                key(rel020),
	"types[].agents.may_resolve":           key(rel020),
	"types[].retention.keep_days":          key(rel030),
}

// checkSupport walks a decoded file, whose keys are all known, and reports what this
// release does not serve and the values outside a closed set. A refused key is refused for
// being written, whatever it holds.
func checkSupport(root *yaml.Node) error {
	var errs []error
	var walk func(n *yaml.Node, path string)
	walk = func(n *yaml.Node, path string) {
		switch n.Kind {
		case yaml.DocumentNode:
			for _, c := range n.Content {
				walk(c, path)
			}
		case yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, path+"[]")
			}
		case yaml.MappingNode:
			for i := 0; i < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				p := k.Value
				switch {
				case path == "groups" || path == "providers" || path == "catalogs":
					walk(v, path+".*") // a name, not a key of the grammar
					continue
				case path != "":
					p = path + "." + k.Value
				}
				r, ok := grammar[p]
				if !ok {
					errs = append(errs, fmt.Errorf("line %d: %s: unknown key", k.Line, p))
					continue
				}
				if !slices.Contains(served, r.since) {
					errs = append(errs, fmt.Errorf("line %d: %s: not supported by this version", k.Line, p))
					continue
				}
				if r.values != nil {
					if err := checkValue(v, p, r.values); err != nil {
						errs = append(errs, err)
					}
					continue
				}
				if !r.leaf {
					walk(v, p)
				}
			}
		}
	}
	walk(root, "")
	return errors.Join(errs...)
}

func checkValue(v *yaml.Node, path string, values map[string]string) error {
	since, ok := values[v.Value]
	if v.Kind != yaml.ScalarNode || !ok {
		names := make([]string, 0, len(values))
		for n := range values {
			names = append(names, n)
		}
		slices.Sort(names)
		return fmt.Errorf("line %d: %s: %q is not one of %s", v.Line, path, v.Value, strings.Join(names, ", "))
	}
	if !slices.Contains(served, since) {
		return fmt.Errorf("line %d: %s: %s: not supported by this version", v.Line, path, v.Value)
	}
	return nil
}
