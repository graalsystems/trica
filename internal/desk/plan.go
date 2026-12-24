package desk

// The plan of one request: which lines its answers open, who holds each of them, and the
// work that follows.

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Plan is what would happen to a request.
type Plan struct {
	Type *RequestType
	// Amount is the amount of the request in cents, nil when the type has none.
	Amount    *int64
	Currency  string
	Approvals []PlannedApproval
	Tasks     []Task
}

// PlannedApproval is one line that the answers open.
type PlannedApproval struct {
	Approval
	// Holder is the group that decides: the line's, or the first of its fallbacks that
	// holds somebody who may. Empty when nobody may: the line would be blocked.
	Holder   string
	Deciders []string
}

// Plan says what would happen to a request of a type, filed by filer for requester (the
// same address when somebody files for themself), with answers as written on a command
// line: a key of a choice, keys separated by commas, a whole number (cents for an amount),
// true or false. The definitions must have passed Validate. Who decides an earlier line
// cannot decide a later one, which the deciders listed here do not show.
func (b *Bundle) Plan(typeKey, requester, filer string, answers map[string]string) (*Plan, error) {
	i := slices.IndexFunc(b.Types, func(t RequestType) bool { return t.Key == typeKey })
	if i < 0 {
		return nil, fmt.Errorf("unknown type %q", typeKey)
	}
	t := &b.Types[i]
	requester, filer = strings.ToLower(requester), strings.ToLower(filer)
	if err := b.mayFile(t, requester, filer); err != nil {
		return nil, err
	}
	a, amount, currency, err := b.read(t, answers)
	if err != nil {
		return nil, err
	}
	p := &Plan{Type: t, Amount: amount, Currency: currency}
	for _, line := range t.Approvals {
		if line.When != nil && !line.When.Holds(a) {
			continue
		}
		planned := PlannedApproval{Approval: line}
		planned.Holder, planned.Deciders = b.holder(append([]string{line.Group}, line.Fallback...),
			map[string]bool{requester: true, filer: true})
		p.Approvals = append(p.Approvals, planned)
	}
	if len(t.Approvals) > 0 && len(p.Approvals) == 0 {
		return nil, errors.New("no approval line applies: the request would be refused")
	}
	slices.SortStableFunc(p.Approvals, func(x, y PlannedApproval) int { return x.Stage - y.Stage })
	for _, task := range t.Tasks {
		if task.When == nil || task.When.Holds(a) {
			p.Tasks = append(p.Tasks, task)
		}
	}
	return p, nil
}

// holder returns the group that decides a line, the first of the list that holds somebody
// not excluded, with those people; "" when nobody may.
func (b *Bundle) holder(groups []string, excluded map[string]bool) (string, []string) {
	for _, g := range groups {
		people := b.people(g)
		maps.DeleteFunc(people, func(p string, _ bool) bool { return excluded[p] })
		if len(people) > 0 {
			return g, slices.Sorted(maps.Keys(people))
		}
	}
	return "", nil
}

func (b *Bundle) mayFile(t *RequestType, requester, filer string) error {
	groups := t.Filing.By
	if requester != filer {
		groups = t.Filing.OnBehalf
	}
	if slices.Contains(groups, Everyone) || b.people(groups...)[filer] {
		return nil
	}
	if requester != filer {
		return fmt.Errorf("%s may not file a %s request for somebody else", filer, t.Key)
	}
	return fmt.Errorf("%s may not file a %s request", filer, t.Key)
}

// read turns answers written as text into what the conditions read.
func (b *Bundle) read(t *RequestType, answers map[string]string) (Answers, *int64, string, error) {
	a := Answers{Values: map[string]any{}, Tags: map[string][]string{}}
	var amount *int64
	currency := ""
	left := maps.Clone(answers)
	var errs []error
	// The fields the plan cannot be drawn without: the amount and what a condition reads.
	needed := map[string]bool{t.AmountFrom: true}
	var conds []*Condition
	for _, l := range t.Approvals {
		conds = append(conds, l.When)
	}
	for _, task := range t.Tasks {
		conds = append(conds, task.When)
	}
	for _, c := range conds {
		if c != nil {
			for _, at := range atoms(*c) {
				needed[at.Field] = true
			}
		}
	}
	for i := range t.Fields {
		f := &t.Fields[i]
		text, ok := left[f.Key]
		delete(left, f.Key)
		if !ok || text == "" {
			if f.Required && needed[f.Key] {
				errs = append(errs, fmt.Errorf("field %q is required", f.Key))
			}
			continue
		}
		value, chosen, err := b.answer(f, text)
		if err != nil {
			errs = append(errs, fmt.Errorf("field %q: %w", f.Key, err))
			continue
		}
		a.Values[f.Key] = value
		for _, ch := range chosen {
			a.Tags[f.Key] = append(a.Tags[f.Key], ch.tags...)
		}
		if f.Key != t.AmountFrom {
			continue
		}
		if n, ok := value.(int64); ok {
			amount, currency = &n, f.Currency
		} else if len(chosen) == 1 && chosen[0].price != nil {
			amount = chosen[0].price
			for _, it := range b.Catalogs[f.Catalog] {
				if it.Key == chosen[0].key {
					currency = it.Currency
				}
			}
		}
		if amount != nil {
			a.Values[amountKey] = *amount
		}
	}
	for _, k := range slices.Sorted(maps.Keys(left)) {
		errs = append(errs, fmt.Errorf("type %s has no field %q", t.Key, k))
	}
	return a, amount, currency, errors.Join(errs...)
}

// answer reads one answer, with the choices it picks on a choice field.
func (b *Bundle) answer(f *Field, text string) (any, []choice, error) {
	pick := func(key string) (choice, error) {
		all := b.choices(f)
		if i := slices.IndexFunc(all, func(c choice) bool { return c.key == key }); i >= 0 {
			return all[i], nil
		}
		return choice{}, fmt.Errorf("%q is not one of its choices", key)
	}
	switch f.Kind {
	case "choice":
		ch, err := pick(text)
		return text, []choice{ch}, err
	case "multi_choice":
		keys := strings.Split(text, ",")
		var chosen []choice
		for _, k := range keys {
			ch, err := pick(k)
			if err != nil {
				return nil, nil, err
			}
			chosen = append(chosen, ch)
		}
		return keys, chosen, nil
	case "number", "amount":
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || n > maxSafe || n < -maxSafe || (f.Kind == "amount" && n < 0) {
			return nil, nil, fmt.Errorf("%q is not a whole number (cents for an amount)", text)
		}
		return n, nil, nil
	case "boolean":
		if text != "true" && text != "false" {
			return nil, nil, fmt.Errorf("%q is not true or false", text)
		}
		return text == "true", nil, nil
	case "date":
		if _, err := time.Parse(time.DateOnly, text); err != nil {
			return nil, nil, fmt.Errorf("%q is not a date (YYYY-MM-DD)", text)
		}
	}
	return text, nil, nil
}
