package desk

import (
	"encoding/json"
	"math"
	"slices"
)

// maxSafe bounds the integers a condition compares: beyond it a browser and the server
// would not read the same number.
const maxSafe = 1<<53 - 1

// Answers is what conditions are read against: the answers of a form by field key, plus
// the amount of the request under "amount" when the type has one, and by field key the
// tags of the chosen items or options.
type Answers struct {
	Values map[string]any
	Tags   map[string][]string
}

// Holds says whether the condition is true of the answers. It never fails: an answer that
// is missing or of another type makes a test false, and not_in the negation of in. The
// browser evaluates the same language (web/src/desk/conditions.ts); the vectors of
// testdata/conditions.json keep the two identical.
func (c Condition) Holds(a Answers) bool {
	switch c.Op {
	case OpAll:
		return !slices.ContainsFunc(c.Sub, func(s Condition) bool { return !s.Holds(a) })
	case OpAny:
		return slices.ContainsFunc(c.Sub, func(s Condition) bool { return s.Holds(a) })
	case OpPresent:
		switch v := a.Values[c.Field].(type) {
		case nil:
			return false
		case string:
			return v != ""
		case []any:
			return len(v) > 0
		case []string:
			return len(v) > 0
		}
		return true
	case OpEquals, OpIn:
		return c.matches(a.Values[c.Field])
	case OpNotIn:
		return !c.matches(a.Values[c.Field])
	case OpHasTag:
		tag, _ := c.value().(string)
		return slices.Contains(a.Tags[c.Field], tag)
	}
	n, ok := integer(a.Values[c.Field])
	if !ok {
		return false
	}
	switch c.Op {
	case OpLT:
		return n < c.Number
	case OpLTE:
		return n <= c.Number
	case OpGT:
		return n > c.Number
	case OpGTE:
		return n >= c.Number
	}
	return false
}

func (c Condition) value() any {
	if len(c.Values) == 0 {
		return nil
	}
	return c.Values[0]
}

// matches says whether the answer, or one of the answers of a multiple choice, is one of
// the values of the condition.
func (c Condition) matches(answer any) bool {
	switch v := answer.(type) {
	case []any:
		return slices.ContainsFunc(v, c.matches)
	case []string:
		return slices.ContainsFunc(v, func(s string) bool { return c.matches(s) })
	}
	return slices.ContainsFunc(c.Values, func(want any) bool {
		switch w := want.(type) {
		case string:
			s, ok := answer.(string)
			return ok && s == w
		case bool:
			b, ok := answer.(bool)
			return ok && b == w
		}
		n, ok := integer(answer)
		w, isInt := integer(want)
		return ok && isInt && n == w
	})
}

// integer reads a whole number, however the answer was decoded. Text is not a number.
func integer(v any) (int64, bool) {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int64:
		n = x
	case float64:
		if x != math.Trunc(x) || math.Abs(x) > maxSafe {
			return 0, false
		}
		n = int64(x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		return integer(f)
	default:
		return 0, false
	}
	return n, n >= -maxSafe && n <= maxSafe
}

// MarshalJSON writes a condition in the form it is read in, which is the one the browser
// evaluates.
func (c Condition) MarshalJSON() ([]byte, error) {
	var arg any
	switch c.Op {
	case OpAll, OpAny:
		arg = c.Sub
	case OpPresent:
		arg = c.Field
	case OpIn, OpNotIn:
		arg = map[string]any{c.Field: c.Values}
	case OpEquals, OpHasTag:
		arg = map[string]any{c.Field: c.value()}
	default:
		arg = map[string]any{c.Field: c.Number}
	}
	return json.Marshal(map[Operator]any{c.Op: arg})
}
