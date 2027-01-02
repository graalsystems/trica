package desk

// The engine of the desk (ADR 0074): the rules of filing and deciding, over the store and
// the definitions in force.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk/provider"
)

var (
	// ErrNoDefinitions says no definitions were ever activated: nothing can be filed.
	ErrNoDefinitions = errors.New("no-definitions")
	// ErrUnknownType says the definitions in force declare no such type.
	ErrUnknownType = errors.New("unknown-type")
	// ErrHumanOnly says the gesture is a person's and the caller is not one.
	ErrHumanOnly = errors.New("human-only")
	// ErrIdentityIncomplete says the caller's token carries no verified e-mail address,
	// which is how the desk knows who somebody is.
	ErrIdentityIncomplete = errors.New("identity-incomplete")
	// ErrNotAllowed says the caller may not file this type, or not for that person.
	ErrNotAllowed = errors.New("not-allowed")
	// ErrNoApprovalRoute says the type declares approvals and none applies to the answers.
	// Such a request is refused: it is never opened without an approval.
	ErrNoApprovalRoute = errors.New("no-approval-route")
)

// Ways a request reaches the desk.
const (
	ViaPortal = "portal"
	ViaAPI    = "api"
	ViaMCP    = "mcp"
)

// Submission is a request as somebody makes it.
type Submission struct {
	Type string
	// Answers are the answers of the form by field key, as decoded from JSON.
	Answers map[string]any
	// For is the beneficiary; nil when the caller asks for themself.
	For *Beneficiary
	Via string
	// IdempotencyKey makes a repeated filing by the same caller return the first ticket.
	IdempotencyKey string
	// WorkItem, when set, names the work item the ticket is filed for. The creation event
	// keeps it; it is no part of what a repeat is compared on.
	WorkItem string
}

// Beneficiary is the person a request is for, when somebody files it for them: a colleague
// by their address, or a future colleague who has none yet. It becomes the requester of
// the ticket.
type Beneficiary struct {
	Email string
	// Name is optional with an address and required without.
	Name string
	// ArrivalDate (YYYY-MM-DD) and Entity go with a future colleague only.
	ArrivalDate string
	Entity      string
}

// Preview is what filing a submission would do.
type Preview struct {
	Type               string
	DefinitionRevision int
	TypeDigest         string
	Title              string
	Form               map[string]any
	FormDigest         string
	AmountCents        *int64
	Currency           string
	// State is the state the ticket would start in.
	State          string
	RequesterEmail string
	RequesterName  string
	// Approvals are the lines the answers open, by stage, with who would hold each.
	Approvals []ApprovalLine
	Labels    Labels
}

// Engine applies the rules of the desk.
type Engine struct {
	Store *Store
	// Opened, when set, runs in the transaction that brings a ticket to "open", at filing
	// or at its last approval, once its tasks exist. Its error cancels the whole change.
	Opened func(ctx context.Context, tx *Tx, t *Ticket) error
	// Blocked, when set, runs in the transaction that finds nobody to decide a requested
	// line, for the administrators to be told. Its error cancels the whole change.
	Blocked func(ctx context.Context, tx *Tx, t *Ticket, line ApprovalLine) error
	// Ports are the adapters that deliver by themselves, by provider name. A provider
	// without one is handed to by a person.
	Ports map[string]provider.Port
	// Inventory is what the desk reads of the inventory, for the object fields. Nil reads
	// the database.
	Inventory Inventory

	mu     sync.Mutex
	parsed map[int]*Definitions // by revision
}

// querier is the pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// definitions returns the set in force as q sees it.
func (e *Engine) definitions(ctx context.Context, q querier) (*Definitions, error) {
	var revision int
	err := q.QueryRow(ctx, `SELECT revision FROM desk_definitions ORDER BY revision DESC LIMIT 1`).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoDefinitions
	}
	if err != nil {
		return nil, err
	}
	return e.definitionsAt(ctx, q, revision)
}

// definitionsAt returns the set of a revision, parsing it once. A ticket is served by the
// revision it was filed under. The digest is read every time: an activation that did not
// commit may have been read in its own transaction, and another content then take its
// revision. The lock is not held while the database is read, which would let a full pool
// deadlock.
func (e *Engine) definitionsAt(ctx context.Context, q querier, revision int) (*Definitions, error) {
	var digest string
	if err := q.QueryRow(ctx, `SELECT digest FROM desk_definitions WHERE revision = $1`, revision).Scan(&digest); err != nil {
		return nil, fmt.Errorf("desk: definitions of revision %d: %w", revision, err)
	}
	e.mu.Lock()
	d := e.parsed[revision]
	e.mu.Unlock()
	if d != nil && d.Digest == digest {
		return d, nil
	}
	d, err := readDefinitions(ctx, q, revision)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.parsed == nil {
		e.parsed = map[int]*Definitions{}
	}
	e.parsed[revision] = d
	return d, nil
}

// person returns the address of a caller who is a person. An API token is a program
// whatever it holds. A token exchanged for a person is that person's, within the limits
// of what it is used for.
func person(p *auth.Principal) (string, error) {
	if p == nil || p.Kind != auth.KindUser {
		return "", ErrHumanOnly
	}
	email := strings.ToLower(strings.TrimSpace(p.Email))
	if email == "" {
		return "", ErrIdentityIncomplete
	}
	return email, nil
}

// draft is a submission that may be filed: the ticket and its approval lines.
type draft struct {
	ticket NewTicket
	lines  []ApprovalLine
}

// prepare checks a submission against a set of definitions. It writes nothing.
func (e *Engine) prepare(ctx context.Context, q Queryer, d *Definitions, s Submission, p *auth.Principal) (*draft, error) {
	filer, err := person(p)
	if err != nil {
		return nil, err
	}
	b := d.Bundle
	var t *RequestType
	for i := range b.Types {
		if b.Types[i].Key == s.Type {
			t = &b.Types[i]
		}
	}
	if t == nil {
		return nil, ErrUnknownType
	}
	n := NewTicket{
		Kind: t.Kind, TypeKey: t.Key, DefinitionRevision: d.Revision, TypeDigest: b.Digests["types/"+t.Key],
		RequesterEmail: filer, RequesterName: p.Name, RequesterSub: p.Subject,
		FiledByActor: p.Subject, FiledByEmail: filer, FiledVia: s.Via, IdempotencyKey: s.IdempotencyKey,
	}
	if t.Routing != nil {
		n.Group = t.Routing.Group
	}
	if f := s.For; f != nil {
		if err := beneficiary(&n, *f, filer); err != nil {
			return nil, err
		}
	}
	if n.RequesterEmail != filer && p.Delegated {
		return nil, fmt.Errorf("%w: a token exchanged for a person files for that person only", ErrNotAllowed)
	}
	if err := b.mayFile(t, n.RequesterEmail, filer); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotAllowed, mayNot(t, n.RequesterEmail != filer))
	}
	f, err := b.fill(t, s.Answers)
	if err != nil {
		return nil, err
	}
	if err := e.resolveDevices(ctx, q, f, n.RequesterEmail); err != nil {
		return nil, err
	}
	n.Form, n.AmountCents, n.Currency = f.form, f.amount, f.currency
	if n.FormDigest, err = FormDigest(f.form); err != nil {
		return nil, err
	}
	n.Title = title(t.Title["en"], f.item)

	out := &draft{ticket: n}
	for i, a := range t.Approvals {
		if a.When != nil && !a.When.Holds(f.answers) {
			continue
		}
		out.lines = append(out.lines, ApprovalLine{
			Stage: a.Stage, Line: i + 1, Group: a.Group, Fallback: a.Fallback, DueDays: a.DueDays, State: ApprovalPending,
		})
	}
	out.ticket.State = StateOpen
	if len(t.Approvals) > 0 {
		if len(out.lines) == 0 {
			return nil, ErrNoApprovalRoute
		}
		out.ticket.State = StateAwaitingApproval
	}
	return out, nil
}

// mayNot words a refusal to file, without the addresses of the people concerned.
func mayNot(t *RequestType, onBehalf bool) string {
	if onBehalf {
		return "you may not file a " + t.Key + " request for somebody else"
	}
	return "you may not file a " + t.Key + " request"
}

// beneficiary makes somebody else the requester of a ticket.
func beneficiary(n *NewTicket, f Beneficiary, filer string) error {
	bad := &InvalidForm{}
	email := strings.ToLower(strings.TrimSpace(f.Email))
	name, err := cleanText(f.Name, 200, false)
	if err != nil {
		bad.add("for.name", "%s", err)
	}
	switch {
	case email != "":
		if len(email) > 254 || !emailPattern.MatchString(email) {
			bad.add("for.email", "is not an e-mail address")
		}
		if f.ArrivalDate != "" || f.Entity != "" {
			bad.add("for", "an arrival date and an entity describe a future colleague, who has no address yet")
		}
	default:
		if name == "" {
			bad.add("for.name", "is required for a future colleague")
		}
		if _, err := time.Parse(time.DateOnly, f.ArrivalDate); err != nil {
			bad.add("for.arrival_date", "wants a date (YYYY-MM-DD)")
		}
		entity, err := cleanText(f.Entity, 200, false)
		if err != nil || entity == "" {
			bad.add("for.entity", "is required for a future colleague, at most 200 characters")
		}
		n.ArrivalDate, n.ArrivalEntity = f.ArrivalDate, entity
	}
	if len(bad.Errors) > 0 {
		return bad
	}
	if email == filer {
		return nil // oneself, by name
	}
	n.RequesterEmail, n.RequesterName, n.RequesterSub = email, name, ""
	return nil
}

// title is what lists and pages call a ticket: the type, and what was chosen.
func title(kind, item string) string {
	if item != "" {
		kind += ": " + item
	}
	if utf8.RuneCountInString(kind) > 200 {
		return string([]rune(kind)[:200])
	}
	return kind
}

// check refuses a submission whose envelope is wrong, whatever the definitions say.
func (s *Submission) check() error {
	bad := &InvalidForm{}
	if s.Via != ViaPortal && s.Via != ViaAPI && s.Via != ViaMCP {
		bad.add("via", "is portal, api or mcp")
	}
	if utf8.RuneCountInString(s.IdempotencyKey) > 200 {
		bad.add("idempotency_key", "is longer than 200 characters")
	}
	if s.WorkItem != "" && !identifier.MatchString(s.WorkItem) {
		bad.add("work_item_key", "is not an identifier")
	}
	if len(bad.Errors) > 0 {
		return bad
	}
	return nil
}

// digest fingerprints a submission as the caller made it, not what the definitions made of
// it, which may differ between a request and its retry.
func (s *Submission) digest() (string, error) {
	raw, err := json.Marshal([]any{s.Type, s.Answers, s.For})
	if err != nil {
		return "", &InvalidForm{Errors: []FieldError{{Field: "answers", Message: "cannot be read"}}}
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Preview says what filing the submission would do, and refuses what File would refuse.
// It writes nothing.
func (e *Engine) Preview(ctx context.Context, s Submission, p *auth.Principal) (*Preview, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	if _, err := e.Store.identify(ctx, p); err != nil {
		return nil, err
	}
	d, err := e.definitions(ctx, e.Store.DB.Pool)
	if err != nil {
		return nil, err
	}
	dr, err := e.prepare(ctx, e.Store.DB.Pool, d, s, p)
	if err != nil {
		return nil, err
	}
	n := dr.ticket
	excluded := map[string]bool{n.RequesterEmail: true, n.FiledByEmail: true}
	for i := range dr.lines {
		l := &dr.lines[i]
		l.Holder, _ = d.Bundle.holder(l.chain(), excluded)
		l.Blocked = l.Holder == ""
	}
	sortLines(dr.lines)
	return &Preview{
		Type: n.TypeKey, DefinitionRevision: n.DefinitionRevision, TypeDigest: n.TypeDigest, Title: n.Title,
		Form: n.Form, FormDigest: n.FormDigest, AmountCents: n.AmountCents, Currency: n.Currency, State: n.State,
		RequesterEmail: n.RequesterEmail, RequesterName: n.RequesterName, Approvals: dr.lines,
		Labels: Labels{Title: d.Bundle.titleText(n.TypeKey, n.Form), bundles: []*Bundle{d.Bundle}},
	}, nil
}

// File stores the ticket of a submission, with its approval plan. It returns false with
// the first ticket when the idempotency key was already used for the same submission.
// What was filed cannot be changed afterwards.
func (e *Engine) File(ctx context.Context, s Submission, p *auth.Principal) (*Ticket, bool, error) {
	if err := s.check(); err != nil {
		return nil, false, err
	}
	// Before anything else, so that a program learns nothing from a retry.
	if _, err := e.Store.identify(ctx, p); err != nil {
		return nil, false, err
	}
	digest, err := s.digest()
	if err != nil {
		return nil, false, err
	}
	var out *Ticket
	var created bool
	err = e.Store.Write(ctx, func(t *Tx) error {
		out, created = nil, false
		if s.IdempotencyKey != "" {
			// A retry gets its ticket even if the definitions have changed since.
			got, err := t.repeated(ctx, p.Subject, s.IdempotencyKey, digest)
			if got != nil || err != nil {
				out = got
				return err
			}
		}
		// Read under the write lock, which an activation takes too: the plan and the
		// revision the ticket keeps are those in force when it commits.
		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		dr, err := e.prepare(ctx, t.tx, d, s, p)
		if err != nil {
			return err
		}
		dr.ticket.RequestDigest = digest
		got, _, err := t.CreateTicket(ctx, dr.ticket)
		if err != nil {
			return err
		}
		if err := t.addLines(ctx, got.ID, dr.lines); err != nil {
			return err
		}
		data := map[string]any{"type": got.TypeKey, "state": got.State, "revision": got.DefinitionRevision, "via": got.FiledVia}
		if s.WorkItem != "" {
			data["work_item"] = s.WorkItem
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: got.ID, Actor: p.Subject, Kind: "ticket.created", Data: data}); err != nil {
			return err
		}
		if got.State == StateAwaitingApproval {
			err = e.settle(ctx, t, d.Bundle, got, p.Subject)
		} else {
			err = e.open(ctx, t, got, p.Subject)
		}
		if err != nil {
			return err
		}
		out, err = t.ticket(ctx, got.ID)
		created = true
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

func (e *Engine) inventory() Inventory {
	if e.Inventory != nil {
		return e.Inventory
	}
	return sqlInventory{}
}

// resolveDevices replaces each device a form chooses by the copy a ticket keeps, read for
// the requester of the submission. A device the inventory does not offer them, for any
// reason, is refused with one message. Nothing is read for a form without such an answer.
func (e *Engine) resolveDevices(ctx context.Context, q Queryer, f *filled, requester string) error {
	bad := &InvalidForm{}
	for _, key := range slices.Sorted(maps.Keys(f.devices)) {
		var dev *Device
		if requester != "" { // a future colleague is nobody the inventory knows
			var err error
			if dev, err = e.inventory().Offered(ctx, q, requester, f.devices[key]); err != nil {
				return err
			}
		}
		if dev == nil {
			bad.add(key, "%s", noDevice)
			continue
		}
		f.form[key] = dev.canonical()
	}
	if len(bad.Errors) > 0 {
		return bad
	}
	return nil
}

// refusedLookup is what any refusal to look people or devices up says: the same text
// whether or not the person, the type, its field or a device exists.
const refusedLookup = "you may not look this up"

// lookupWho tells whose devices a caller asks for, refusing the right to ask for somebody
// else. self is the address of the session, never a parameter.
func lookupWho(b *Bundle, t *RequestType, delegated bool, self, forEmail string) (string, error) {
	refused := fmt.Errorf("%w: %s", ErrNotAllowed, refusedLookup)
	forEmail = normalise(forEmail)
	if forEmail == "" || forEmail == self {
		if t != nil && self != "" && b.mayFile(t, self, self) != nil {
			return "", refused
		}
		return self, nil
	}
	if delegated || t == nil || self == "" || b.mayFile(t, forEmail, self) != nil {
		return "", refused
	}
	return forEmail, nil
}

// typeOf finds a type of the definitions in force, nil when there is none such.
func (e *Engine) typeOf(ctx context.Context, key string) (*Definitions, *RequestType, error) {
	d, err := e.definitions(ctx, e.Store.DB.Pool)
	if err != nil {
		return nil, nil, err
	}
	for i := range d.Bundle.Types {
		if d.Bundle.Types[i].Key == key {
			return d, &d.Bundle.Types[i], nil
		}
	}
	return d, nil, nil
}

// ErrUnknownField says the type has no object field of that key.
var ErrUnknownField = errors.New("unknown-field")

// Options lists the devices an object field offers: the caller's, or those of forEmail
// when the type lets the caller file on behalf. Only the session says who the caller is.
// A text narrows the list, by name, model or serial number.
func (e *Engine) Options(ctx context.Context, p *auth.Principal, typeKey, fieldKey, forEmail, text string) ([]Device, error) {
	if _, err := person(p); err != nil {
		return nil, err
	}
	d, t, err := e.typeOf(ctx, typeKey)
	if err != nil {
		return nil, err
	}
	self, _, err := e.Store.reader(ctx, p)
	if err != nil {
		return nil, err
	}
	who, err := lookupWho(d.Bundle, t, p.Delegated, self, forEmail)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrUnknownType
	}
	if !slices.ContainsFunc(t.Fields, func(f Field) bool { return f.Key == fieldKey && f.Kind == "object" }) {
		return nil, ErrUnknownField
	}
	out := []Device{}
	if who == "" {
		return out, nil
	}
	all, err := e.inventory().Devices(ctx, e.Store.DB.Pool, who)
	if err != nil {
		return nil, err
	}
	text = strings.ToLower(strings.TrimSpace(text))
	for _, dev := range all {
		if text == "" || strings.Contains(strings.ToLower(dev.Name+"\n"+dev.Model+"\n"+dev.Serial), text) {
			out = append(out, dev)
		}
	}
	return out, nil
}

// People searches the people of the inventory for somebody who files a type on behalf.
func (e *Engine) People(ctx context.Context, p *auth.Principal, typeKey, text string) ([]Person, error) {
	self, err := person(p)
	if err != nil {
		return nil, err
	}
	d, t, err := e.typeOf(ctx, typeKey)
	if err != nil {
		return nil, err
	}
	if p.Delegated || t == nil || d.Bundle.mayFile(t, "", self) != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotAllowed, refusedLookup)
	}
	out, err := e.inventory().People(ctx, e.Store.DB.Pool, text)
	if out == nil {
		out = []Person{}
	}
	return out, err
}
