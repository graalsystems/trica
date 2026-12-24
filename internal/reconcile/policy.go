// Package reconcile is the single place that turns observations into
// inventory state. Collectors, the agent, the declaration files, the UI and
// the MCP tools all submit sdk.Batch values here; nothing else writes to the
// objects, claims, history and relation tables.
package reconcile

import (
	"path"
	"strings"
	"time"

	"github.com/graalsystems/trica/pkg/sdk"
)

// PriorityRule orders sources for the attributes it matches. Attribute is a
// "type.attribute" glob ("device.os_version", "*.owner", "rack.*"). Sources
// is an ordered list of source globs ("user:*", "redfish:*"); earlier wins.
// Example from the specification: the version comes from the equipment, the
// owner comes from manual entry.
type PriorityRule struct {
	Attribute string   `yaml:"attribute" json:"attribute"`
	Sources   []string `yaml:"sources" json:"sources"`
}

// Policy configures the engine.
type Policy struct {
	// Priorities, first matching rule wins. Sources a rule does not list rank
	// after the listed ones, by the default order.
	Priorities []PriorityRule `yaml:"priorities" json:"priorities"`
	// Propose lists source globs whose batches are queued as proposals for
	// human approval instead of being applied ("mcp:*", "deduce:*").
	Propose []string `yaml:"propose" json:"propose"`
	// AbsentAfter is how long an observed object may go unseen before it is
	// marked absent. Zero means 30 minutes.
	AbsentAfter time.Duration `yaml:"absent_after" json:"absent_after"`
	// ConfirmEvery is how often an unchanged value (an object seen again, a
	// claim or a relation claim confirmed) has its last_seen moved forward.
	// Every such move is an UPDATE, hence WAL: confirming everything on every
	// run produced ~20 MB of WAL a minute for a 2 GB database. Zero means a
	// third of AbsentAfter, so that an object is still refreshed at least
	// twice before the absence sweep could mark it absent.
	ConfirmEvery time.Duration `yaml:"confirm_every" json:"confirm_every"`
	// SourceSilentAfter bounds how long a source that has stopped succeeding
	// keeps the objects it claims from being marked absent. Zero means 7 days.
	SourceSilentAfter time.Duration `yaml:"source_silent_after" json:"source_silent_after"`
	// MaxObservedAge bounds how old a batch's observed_at may be, per source
	// kind (the part of the source before the first ':'; "*" is the fallback
	// for kinds other than user and token). An older batch is rejected with
	// ErrRejected. Kinds not listed use the defaults below.
	MaxObservedAge map[string]time.Duration `yaml:"max_observed_age" json:"max_observed_age"`
}

// Default observed_at windows. API callers (user, token) have no spool, so a
// batch is observed "now"; collectors and the agent may replay a transport
// disk spool after an outage (ADR 0008), hence a week.
const (
	DefaultMaxObservedAge    = 7 * 24 * time.Hour
	DefaultAPIMaxObservedAge = 15 * time.Minute
)

// sourceKind is the part of a source before its first ':'.
func sourceKind(source string) string {
	kind, _, _ := strings.Cut(source, ":")
	return kind
}

func (p Policy) maxObservedAge(source string) time.Duration {
	kind := sourceKind(source)
	if d, ok := p.MaxObservedAge[kind]; ok && d > 0 {
		return d
	}
	if apiCaller(source) {
		return DefaultAPIMaxObservedAge
	}
	if d, ok := p.MaxObservedAge["*"]; ok && d > 0 {
		return d
	}
	return DefaultMaxObservedAge
}

// DefaultAbsentAfter applies when Policy.AbsentAfter is zero.
const DefaultAbsentAfter = 30 * time.Minute

func (p Policy) absentAfter() time.Duration {
	if p.AbsentAfter <= 0 {
		return DefaultAbsentAfter
	}
	return p.AbsentAfter
}

// DefaultSourceSilentAfter applies when Policy.SourceSilentAfter is zero.
const DefaultSourceSilentAfter = 7 * 24 * time.Hour

func (p Policy) sourceSilentAfter() time.Duration {
	if p.SourceSilentAfter <= 0 {
		return DefaultSourceSilentAfter
	}
	return p.SourceSilentAfter
}

// confirmEvery is the minimum age of a last_seen before an unchanged value
// is confirmed again. It never exceeds AbsentAfter/2, whatever is configured:
// a coarser heartbeat could let a live object cross the absence cutoff.
func (p Policy) confirmEvery() time.Duration {
	limit := p.absentAfter() / 2
	d := p.ConfirmEvery
	if d <= 0 {
		d = p.absentAfter() / 3
	}
	if d > limit {
		d = limit
	}
	return d
}

// Proposes reports whether batches from source go to the proposal queue.
func (p Policy) Proposes(source string) bool {
	for _, g := range p.Propose {
		if globMatch(g, source) {
			return true
		}
	}
	return false
}

func globMatch(pattern, s string) bool {
	ok, err := path.Match(pattern, s)
	if err == nil && ok {
		return true
	}
	// path.Match stops "*" at "/": sources and attributes never contain one,
	// but be lenient with a trailing "*" over anything.
	if strings.HasSuffix(pattern, "*") && strings.HasPrefix(s, strings.TrimSuffix(pattern, "*")) {
		return true
	}
	return false
}

var confidenceRank = map[sdk.Confidence]int{sdk.Observed: 3, sdk.Deduced: 2, sdk.Declared: 1}

// candidate is one claim competing for an attribute's resolved value.
type candidate struct {
	Source     string
	Value      []byte
	Confidence sdk.Confidence
	LastSeen   time.Time
	Author     string
}

// builtinPriorities apply after the configured ones, for the attributes no
// configured rule matches. A person who renames a place (ADR 0067) is not
// overruled by the declaration file that created it, however recently the
// file was applied: a name said by a person outranks the other sources, and
// withdrawing it hands the name back to them.
var builtinPriorities = func() []PriorityRule {
	var rules []PriorityRule
	for _, t := range []string{"site", "building", "room", "row", "aisle", "rack"} {
		rules = append(rules, PriorityRule{Attribute: t + ".name", Sources: []string{"user:*"}})
	}
	return rules
}()

// rank returns the position of source in the rule matching typ.attr, or -1.
func (p Policy) rank(typ, attr, source string) int {
	key := typ + "." + attr
	for _, rules := range [][]PriorityRule{p.Priorities, builtinPriorities} {
		if i := rankIn(rules, key, source); i >= 0 {
			return i
		}
	}
	return -1
}

// rankIn is rank over one list of rules: the first rule matching key decides.
func rankIn(rules []PriorityRule, key, source string) int {
	for _, r := range rules {
		if !globMatch(r.Attribute, key) {
			continue
		}
		for i, g := range r.Sources {
			if globMatch(g, source) {
				return i
			}
		}
		return len(r.Sources)
	}
	return -1
}

// better reports whether a beats b for typ.attr. Default order: the rule's
// source order, then observed > deduced > declared, then the most recently
// confirmed, then the source name for determinism.
func (p Policy) better(typ, attr string, a, b candidate) bool {
	ra, rb := p.rank(typ, attr, a.Source), p.rank(typ, attr, b.Source)
	if ra != rb {
		return ra < rb
	}
	if ca, cb := confidenceRank[a.Confidence], confidenceRank[b.Confidence]; ca != cb {
		return ca > cb
	}
	if !a.LastSeen.Equal(b.LastSeen) {
		return a.LastSeen.After(b.LastSeen)
	}
	return a.Source < b.Source
}

// winner picks the resolved claim among cands (non-empty).
func (p Policy) winner(typ, attr string, cands []candidate) candidate {
	w := cands[0]
	for _, c := range cands[1:] {
		if p.better(typ, attr, c, w) {
			w = c
		}
	}
	return w
}
