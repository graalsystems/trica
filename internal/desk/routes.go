package desk

// The proofs of the approval lines. A request whose answers no line reads is refused at
// filing, and a line nobody may decide stays blocked: both are found here, by trying every
// answer that changes which lines apply and every pair of requester and filer.

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// maxCases bounds the combinations of answers tried for one type.
const maxCases = 4096

// sample is one way to answer a field, as far as the approval lines can tell.
type sample struct {
	value  any
	tags   []string
	amount *int64
}

// atoms returns the plain conditions inside a condition.
func atoms(c Condition) []Condition {
	if c.Op != OpAll && c.Op != OpAny {
		return []Condition{c}
	}
	var out []Condition
	for _, s := range c.Sub {
		out = append(out, atoms(s)...)
	}
	return out
}

// bounds returns the numbers around which the conditions on a field change their mind.
func bounds(conds []Condition, field string, negative bool) []int64 {
	set := map[int64]bool{0: true}
	add := func(n int64) {
		for _, v := range []int64{n - 1, n, n + 1} {
			if negative || v >= 0 {
				set[v] = true
			}
		}
	}
	for _, c := range conds {
		if c.Field != field {
			continue
		}
		switch c.Op {
		case OpLT, OpLTE, OpGT, OpGTE:
			add(c.Number)
		case OpEquals, OpIn, OpNotIn:
			for _, v := range c.Values {
				if n, ok := integer(v); ok {
					add(n)
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// samples returns the ways of answering a field that the conditions can tell apart.
func (b *Bundle) samples(t *RequestType, f *Field, conds []Condition) []sample {
	var mine []Condition
	for _, c := range conds {
		if c.Field == f.Key || (c.Field == amountKey && t.AmountFrom == f.Key) {
			mine = append(mine, c)
		}
	}
	// signature tells apart the samples by the truth of each condition on them.
	signature := func(s sample) string {
		a := Answers{Values: map[string]any{f.Key: s.value}, Tags: map[string][]string{f.Key: s.tags}}
		if s.amount != nil {
			a.Values[amountKey] = *s.amount
		}
		sig := make([]byte, len(mine))
		for i, c := range mine {
			sig[i] = '0'
			if c.Holds(a) {
				sig[i] = '1'
			}
		}
		return string(sig)
	}
	var out []sample
	seen := map[string]bool{}
	add := func(s sample) {
		if sig := signature(s); !seen[sig] {
			seen[sig] = true
			out = append(out, s)
		}
	}
	number := func(n int64) sample {
		s := sample{value: n}
		if t.AmountFrom == f.Key {
			s.amount = &n
		}
		return s
	}

	switch f.Kind {
	case "choice":
		for _, ch := range b.choices(f) {
			s := sample{value: ch.key, tags: ch.tags}
			if t.AmountFrom == f.Key {
				s.amount = ch.price
			}
			add(s)
		}
	case "multi_choice":
		var single []sample
		for _, ch := range b.choices(f) {
			s := sample{value: []string{ch.key}, tags: ch.tags}
			single = append(single, s)
			add(s)
		}
		// Every set of choices that the conditions can tell from the smaller ones.
		for i := 0; i < len(out) && len(out) <= maxCases; i++ {
			for _, s := range single {
				keys, _ := out[i].value.([]string)
				more, _ := s.value.([]string)
				add(sample{value: append(slices.Clone(keys), more...), tags: append(slices.Clone(out[i].tags), s.tags...)})
			}
		}
	case "boolean":
		add(sample{value: true})
		add(sample{value: false})
	case "number", "amount":
		for _, n := range bounds(mine, f.Key, f.Kind == "number") {
			add(number(n))
		}
		if t.AmountFrom == f.Key {
			for _, n := range bounds(mine, amountKey, false) {
				add(number(n))
			}
		}
	default:
		add(sample{value: "\x00other"})
		for _, c := range mine {
			for _, v := range c.Values {
				add(sample{value: v})
			}
		}
	}
	if !f.Required {
		add(sample{})
	}
	return out
}

// routes proves, for a type whose names are sound, that every request finds an approval
// line, that no amount is left between the lines, and that each line that applies finds a
// decider whoever asks and whoever files.
func (c *checker) routes(t *RequestType) {
	where := "type " + t.Key
	if len(t.Approvals) == 0 {
		if t.AmountFrom != "" {
			c.failf(where, "amount_from is set and no approval line covers any amount")
		}
		return
	}
	// An amount field is read under its own key as well as under "amount".
	alias := ""
	for _, f := range t.Fields {
		if f.Key == t.AmountFrom && f.Kind == "amount" {
			alias = f.Key
		}
	}
	var conds []Condition
	readsAmount := make([]bool, len(t.Approvals))
	for i, a := range t.Approvals {
		if a.When == nil {
			continue
		}
		for _, at := range atoms(*a.When) {
			conds = append(conds, at)
			if at.Field == amountKey || (alias != "" && at.Field == alias && at.Op != OpPresent) {
				readsAmount[i] = true
			}
		}
	}
	read := map[string]bool{t.AmountFrom: true}
	for _, at := range conds {
		if at.Field == amountKey {
			read[t.AmountFrom] = true
		} else {
			read[at.Field] = true
		}
	}
	var fields []*Field
	var choices [][]sample
	cases := 1
	for i := range t.Fields {
		f := &t.Fields[i]
		if !read[f.Key] {
			continue
		}
		s := c.b.samples(t, f, conds)
		fields, choices = append(fields, f), append(choices, s)
		if cases *= max(len(s), 1); cases > maxCases {
			c.failf(where, "the approval conditions make more than %d combinations of answers to prove", maxCases)
			return
		}
	}

	amounts := append(bounds(conds, amountKey, false), bounds(conds, alias, false)...)
	slices.Sort(amounts)
	amounts = slices.Compact(amounts)
	reached := make([]bool, len(t.Approvals))
	sets := map[string]lineSet{}
	var uncovered, hole bool
	for n := range cases {
		a := Answers{Values: map[string]any{}, Tags: map[string][]string{}}
		var said []string
		rest := n
		for i, f := range fields {
			s := choices[i][rest%len(choices[i])]
			rest /= len(choices[i])
			if s.value != nil {
				a.Values[f.Key], a.Tags[f.Key] = s.value, s.tags
				said = append(said, describe(f.Key, s.value))
			}
			if s.amount != nil {
				a.Values[amountKey] = *s.amount
				if f.Kind != "amount" {
					said = append(said, fmt.Sprintf("amount %d", *s.amount))
				}
			}
		}
		text := strings.Join(said, ", ")
		var lines []int
		for i, ap := range t.Approvals {
			if ap.When == nil || ap.When.Holds(a) {
				lines = append(lines, i)
				reached[i] = true
			}
		}
		if len(lines) == 0 {
			if !uncovered {
				c.failf(where, "no approval line covers a request with %s", text)
				uncovered = true
			}
			continue
		}
		if key := fmt.Sprint(lines); sets[key].lines == nil {
			sets[key] = lineSet{lines: lines, request: text}
		}
		if t.AmountFrom == "" {
			continue
		}
		// Above the first amount a line reads, every amount must be read by one: a gap
		// between two thresholds must not hide behind a line that always applies.
		covered := false
		for _, amount := range amounts {
			a.Values[amountKey] = amount
			if alias != "" {
				a.Values[alias] = amount
			}
			now := false
			for i, ap := range t.Approvals {
				if readsAmount[i] && ap.When.Holds(a) {
					now, reached[i] = true, true
				}
			}
			if covered && !now && !hole {
				c.failf(where, "no approval line covers amount %d: the lines that read the amount leave it out (%s)", amount, text)
				hole = true
			}
			covered = covered || now
		}
	}
	for i, ok := range reached {
		if !ok {
			c.failf(where, "approval %d never applies", i+1)
		}
	}
	c.deciders(t, sets)
}

// lineSet is the lines that apply to some request, with one such request in words.
type lineSet struct {
	lines   []int
	request string
}

func describe(field string, v any) string {
	switch x := v.(type) {
	case []string:
		return field + " " + strings.Join(x, "+")
	case string:
		if x == "\x00other" {
			return field + " (another value)"
		}
		return field + " " + x
	case int64:
		return field + " " + strconv.FormatInt(x, 10)
	}
	return fmt.Sprintf("%s %v", field, v)
}

// filers returns the pairs of requester and filer a type accepts, over the people the
// definitions name. The empty string is somebody in no group, such as a colleague who has
// not arrived yet.
func (b *Bundle) filers(t *RequestType) [][2]string {
	all := b.people(slices.Collect(maps.Keys(b.Groups))...)
	all[""] = true
	everybody := slices.Sorted(maps.Keys(all))
	allowed := func(groups []string) []string {
		if slices.Contains(groups, Everyone) {
			return everybody
		}
		return slices.Sorted(maps.Keys(b.people(groups...)))
	}
	var out [][2]string
	for _, p := range allowed(t.Filing.By) {
		out = append(out, [2]string{p, p})
	}
	for _, filer := range allowed(t.Filing.OnBehalf) {
		for _, requester := range everybody {
			if requester != filer || requester == "" {
				out = append(out, [2]string{requester, filer})
			}
		}
	}
	return out
}

func who(email string) string {
	if email == "" {
		return "somebody in no group"
	}
	return email
}

// deciders proves that every line of every set of lines finds a decider.
func (c *checker) deciders(t *RequestType, sets map[string]lineSet) {
	pairs := c.b.filers(t)
	reported := map[int]bool{}
	for _, key := range slices.Sorted(maps.Keys(sets)) {
		set := sets[key]
		p := c.b.newPool(t, set.lines)
		tried := map[string]bool{}
		for _, pair := range pairs {
			excluded, sig := p.without(pair[0], pair[1])
			if tried[sig] {
				continue
			}
			tried[sig] = true
			line, ok := p.stuck(excluded)
			if !ok || reported[line] {
				continue
			}
			reported[line] = true
			c.failf("type "+t.Key, "approval %d (group %s) can be left with nobody to decide it: request of %s filed by %s, with %s",
				line+1, t.Approvals[line].Group, who(pair[0]), who(pair[1]), set.request)
		}
	}
}

// pool is the people who may decide a set of lines. Those who belong to the same groups of
// the same lines are interchangeable, so they are counted rather than named.
type pool struct {
	t     *RequestType
	lines []int
	class map[string]int // person to class
	size  []int
	// tiers lists, by line then by group then fallback, the classes that hold members.
	tiers [][][]int
}

func (b *Bundle) newPool(t *RequestType, lines []int) *pool {
	p := &pool{t: t, lines: lines, class: map[string]int{}}
	membership := map[string][]string{}
	for l, i := range lines {
		a := t.Approvals[i]
		for tier, g := range append([]string{a.Group}, a.Fallback...) {
			for m := range b.people(g) {
				membership[m] = append(membership[m], fmt.Sprintf("%d.%d", l, tier))
			}
		}
	}
	classes := map[string]int{}
	for _, m := range slices.Sorted(maps.Keys(membership)) {
		sig := strings.Join(membership[m], " ")
		n, ok := classes[sig]
		if !ok {
			n = len(p.size)
			classes[sig] = n
			p.size = append(p.size, 0)
		}
		p.class[m] = n
		p.size[n]++
	}
	for _, i := range lines {
		a := t.Approvals[i]
		var tiers [][]int
		for _, g := range append([]string{a.Group}, a.Fallback...) {
			in := map[int]bool{}
			for m := range b.people(g) {
				in[p.class[m]] = true
			}
			tiers = append(tiers, slices.Sorted(maps.Keys(in)))
		}
		p.tiers = append(p.tiers, tiers)
	}
	return p
}

// without returns how many of each class are left once the requester and the filer are
// set aside, with a signature of that.
func (p *pool) without(requester, filer string) ([]int, string) {
	left := slices.Clone(p.size)
	if n, ok := p.class[requester]; ok {
		left[n]--
	}
	if n, ok := p.class[filer]; ok && filer != requester {
		left[n]--
	}
	return left, fmt.Sprint(left)
}

// stuck searches the orders and choices of the deciders, stage by stage, for one that
// leaves a line with nobody: a person decides one line of a ticket at most, and a
// fallback serves only when nobody before it may decide. It returns that line's index in
// the type.
func (p *pool) stuck(left []int) (int, bool) {
	done := make([]bool, len(p.lines))
	left = slices.Clone(left)
	seen := map[string]bool{}
	var search func() (int, bool)
	search = func() (int, bool) {
		key := fmt.Sprint(done, left)
		if seen[key] {
			return 0, false
		}
		seen[key] = true
		stage := 0
		for l, i := range p.lines {
			if s := p.t.Approvals[i].Stage; !done[l] && (stage == 0 || s < stage) {
				stage = s
			}
		}
		for l, i := range p.lines {
			if done[l] || p.t.Approvals[i].Stage != stage {
				continue
			}
			var free []int
			for _, tier := range p.tiers[l] {
				for _, n := range tier {
					if left[n] > 0 {
						free = append(free, n)
					}
				}
				if len(free) > 0 {
					break
				}
			}
			if len(free) == 0 {
				return i, true
			}
			for _, n := range free {
				done[l], left[n] = true, left[n]-1
				line, stuck := search()
				done[l], left[n] = false, left[n]+1
				if stuck {
					return line, true
				}
			}
		}
		return 0, false
	}
	return search()
}
