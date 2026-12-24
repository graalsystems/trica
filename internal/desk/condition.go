package desk

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Operator is one of the closed set of a condition. There is no expression language.
type Operator string

// The operators of a condition. All and Any hold plain conditions, never each other.
const (
	OpEquals  Operator = "equals"
	OpIn      Operator = "in"
	OpNotIn   Operator = "not_in"
	OpHasTag  Operator = "has_tag"
	OpPresent Operator = "present"
	OpLT      Operator = "lt"
	OpLTE     Operator = "lte"
	OpGT      Operator = "gt"
	OpGTE     Operator = "gte"
	OpAll     Operator = "all"
	OpAny     Operator = "any"
)

var operators = []Operator{OpEquals, OpIn, OpNotIn, OpHasTag, OpPresent, OpLT, OpLTE, OpGT, OpGTE, OpAll, OpAny}

// Condition is a test on the answers of a form, written as a mapping with one operator:
// {equals: {entity: fr}}, {present: old_device}, {all: [...]}.
type Condition struct {
	Op Operator
	// Field is the field tested; empty for all and any.
	Field string
	// Values holds the value of equals and has_tag, or the list of in and not_in: strings,
	// booleans or integers.
	Values []any
	// Number is the bound of lt, lte, gt and gte: an integer, cents for an amount.
	Number int64
	// Sub holds the conditions of all and any.
	Sub []Condition
}

// UnmarshalYAML reads a condition, refusing whatever is outside the closed language.
func (c *Condition) UnmarshalYAML(n *yaml.Node) error {
	got, err := parseCondition(n, true)
	if err != nil {
		return err
	}
	*c = got
	return nil
}

func condErr(n *yaml.Node, format string, a ...any) error {
	return fmt.Errorf("line %d: condition: "+format, append([]any{n.Line}, a...)...)
}

// one returns the only key and value of a mapping.
func one(n *yaml.Node, want string) (string, *yaml.Node, error) {
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 {
		return "", nil, condErr(n, "want %s", want)
	}
	return n.Content[0].Value, n.Content[1], nil
}

func parseCondition(n *yaml.Node, compound bool) (Condition, error) {
	var c Condition
	op, arg, err := one(n, "a mapping with exactly one operator")
	if err != nil {
		return c, err
	}
	c.Op = Operator(op)
	if !slices.Contains(operators, c.Op) {
		names := make([]string, len(operators))
		for i, o := range operators {
			names[i] = string(o)
		}
		return c, condErr(n, "unknown operator %q, want one of %s", op, strings.Join(names, ", "))
	}
	switch c.Op {
	case OpAll, OpAny:
		if !compound {
			return c, condErr(n, "all and any hold plain conditions only (one level)")
		}
		if arg.Kind != yaml.SequenceNode || len(arg.Content) == 0 {
			return c, condErr(n, "%s wants a list of conditions", op)
		}
		for _, item := range arg.Content {
			sub, err := parseCondition(item, false)
			if err != nil {
				return c, err
			}
			c.Sub = append(c.Sub, sub)
		}
		return c, nil
	case OpPresent:
		if arg.Kind != yaml.ScalarNode || arg.ShortTag() != "!!str" || arg.Value == "" {
			return c, condErr(n, "present wants a field key")
		}
		c.Field = arg.Value
		return c, nil
	}
	field, value, err := one(arg, fmt.Sprintf("%s: {field: value}", op))
	if err != nil {
		return c, err
	}
	c.Field = field
	switch c.Op {
	case OpLT, OpLTE, OpGT, OpGTE:
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" || value.Decode(&c.Number) != nil {
			return c, condErr(n, "%s wants an integer (cents for an amount)", op)
		}
	case OpIn, OpNotIn:
		if value.Kind != yaml.SequenceNode || len(value.Content) == 0 {
			return c, condErr(n, "%s wants a list of values", op)
		}
		for _, item := range value.Content {
			v, err := scalar(item)
			if err != nil {
				return c, err
			}
			c.Values = append(c.Values, v)
		}
	default:
		v, err := scalar(value)
		if err != nil {
			return c, err
		}
		if _, isString := v.(string); c.Op == OpHasTag && !isString {
			return c, condErr(n, "has_tag wants a tag")
		}
		c.Values = []any{v}
	}
	return c, nil
}

// scalar reads a string, a boolean or an integer. A date stays the text that was written.
func scalar(n *yaml.Node) (any, error) {
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!str", "!!timestamp":
			return n.Value, nil
		case "!!bool":
			var b bool
			err := n.Decode(&b)
			return b, err
		case "!!int":
			var i int64
			err := n.Decode(&i)
			return i, err
		}
	}
	return nil, condErr(n, "a value is a string, a boolean or an integer")
}

// UnmarshalYAML reads an option: its key alone, or a mapping. The strictness of the
// decoder does not reach inside a custom unmarshaler, so the keys are checked here.
func (o *Option) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" || n.Value == "" {
			return fmt.Errorf("line %d: an option needs a key", n.Line)
		}
		o.Key = n.Value
		return nil
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if _, ok := grammar["types[].fields[].options[]."+k.Value]; !ok {
				return fmt.Errorf("line %d: field %s not found in an option", k.Line, k.Value)
			}
			if seen[k.Value] {
				return fmt.Errorf("line %d: key %q already defined", k.Line, k.Value)
			}
			seen[k.Value] = true
		}
		type plain Option
		return n.Decode((*plain)(o))
	}
	return fmt.Errorf("line %d: an option is a key or a mapping", n.Line)
}
