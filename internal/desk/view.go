package desk

// A ticket as somebody reads it: the answers in words, the approval plan, the work, the
// comments they may read, and what they may do now.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
)

// Things somebody may do on a ticket.
const (
	ActComment         = "comment"
	ActCommentInternal = "comment_internal"
	// ActAttach is adding a file to the ticket: whoever may comment, while it is not over.
	ActAttach = "attach"
	ActCancel = "cancel"
	ActDecide = "decide"
)

// Blocked is something somebody might do on a ticket and may not now, with the reason as
// a code.
type Blocked struct {
	Action string
	Reason string
}

// Answer is one answer of the form, with the labels of the revision the ticket was filed
// under.
type Answer struct {
	Key   string
	Kind  string
	Label Text
	Value any
	// Choices are the chosen values of a choice field, in words.
	Choices  []Choice
	Currency string
}

// LineView is an approval line as somebody reads it.
type LineView struct {
	ApprovalLine
	// MayDecide says the reader is who may decide this line now.
	MayDecide bool
}

// Duplicate is another ticket that asks for the same catalogue item for the same person.
type Duplicate struct {
	Key       string
	State     string
	CreatedAt time.Time
}

// Details is a ticket with everything its reader may see of it.
type Details struct {
	Ticket  *Ticket
	Type    *RequestType // in the revision the ticket was filed under
	Labels  Labels
	Answers []Answer
	Lines   []LineView
	Tasks   []TicketTask
	// Comments holds the internal notes for the people who work the ticket only.
	Comments []Comment
	// Duplicates is told to who may approve the ticket and to desk administrators.
	Duplicates []Duplicate
	// Attachments are the files of the ticket, without their bytes, in the order they were
	// attached.
	Attachments []Attachment
	// ApprovalDigest is what a decision taken now would keep: an approver sends it back to
	// say what they read (DecideRead).
	ApprovalDigest string
	// TaskActions is what the reader may do now on each task, by its identifier.
	TaskActions map[string][]string
	// Insider says the reader works the ticket. What a provider was told and its link,
	// and the notes of the work, are blanked for anybody else.
	Insider bool
	Allowed []string
	Blocked []Blocked
}

// FirstDecision is the time of the first decision a person took on the ticket, nil when none
// was: what an attachment added later was not seen by. A delay that rejects is nobody's decision.
func (d *Details) FirstDecision() *time.Time {
	var first *time.Time
	for _, l := range d.Lines {
		if l.DecidedAt != nil && l.DecidedByActor != "" && l.DecidedByActor != deskSystem && (first == nil || l.DecidedAt.Before(*first)) {
			first = l.DecidedAt
		}
	}
	return first
}

func (d *Details) allow(action string) { d.Allowed = append(d.Allowed, action) }
func (d *Details) block(action, reason string) {
	d.Blocked = append(d.Blocked, Blocked{Action: action, Reason: reason})
}

var ticketKeyPattern = regexp.MustCompile(`^(REQ|INC)-[0-9]{6,19}$`)

// TicketID returns the identifier of a ticket named by its identifier or its key. It says
// nothing of who may see it: that is the caller's next question.
func (s *Store) TicketID(ctx context.Context, ref string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	if !ticketKeyPattern.MatchString(ref) {
		return "", store.ErrNotFound
	}
	var id string
	err := s.DB.Pool.QueryRow(ctx, `SELECT id::text FROM desk_tickets WHERE key = $1`, ref).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", store.ErrNotFound
	}
	return id, err
}

// read runs fn in a transaction that writes nothing and takes no lock.
func (s *Store) read(ctx context.Context, fn func(*Tx) error) error {
	return s.DB.InTx(ctx, func(tx pgx.Tx) error { return fn(&Tx{tx: tx}) })
}

// View returns a ticket a caller, person or software agent, may see, named by identifier
// or key, and store.ErrNotFound for any other.
func (e *Engine) View(ctx context.Context, ref string, by Viewer) (*Details, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return nil, err
	}
	id, err := e.Store.TicketID(ctx, ref)
	if err != nil {
		return nil, err
	}
	var out *Details
	err = e.Store.read(ctx, func(t *Tx) error {
		current, err := e.inForce(ctx, t.tx)
		if err != nil {
			return err
		}
		if current == nil {
			return store.ErrNotFound // a ticket is filed under definitions
		}
		ticket, err := visible(ctx, t.tx, current, c, id)
		if err != nil {
			return err
		}
		out, err = e.details(ctx, t, ticket, by, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (e *Engine) details(ctx context.Context, t *Tx, ticket *Ticket, by Viewer, c caller) (*Details, error) {
	// An agent has no address, and no address is an agent's.
	agent := c.kind == memberSource
	email := ""
	if !agent {
		email = c.member
	}
	d := &Details{Ticket: ticket, Answers: []Answer{}, Lines: []LineView{}, Duplicates: []Duplicate{}, Attachments: []Attachment{},
		Allowed: []string{}, Blocked: []Blocked{},
		TaskActions: map[string][]string{}}
	filed, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
	if err != nil {
		return nil, err
	}
	d.Type = filed.Bundle.requestType(ticket.TypeKey)
	// An agent sees a ticket only through a group that works it.
	if d.Insider = agent; !agent {
		if d.Insider, err = t.insider(ctx, ticket, email, by.DeskAdmin); err != nil {
			return nil, err
		}
	}
	// An anonymised ticket has no form left.
	var form map[string]any
	if len(ticket.Form) > 0 && d.Type != nil {
		if form, err = t.filedForm(ctx, ticket); err != nil {
			return nil, err
		}
		d.Answers = filed.Bundle.answersInWords(d.Type, form)
	}
	if d.Attachments, err = t.attachments(ctx, ticket.ID); err != nil {
		return nil, err
	}
	d.ApprovalDigest = DecisionDigest(ticket.FormDigest, refsOf(d.Attachments))
	lines, err := t.lines(ctx, ticket.ID)
	if err != nil {
		return nil, err
	}
	current, err := e.definitions(ctx, t.tx)
	if err != nil {
		return nil, err
	}
	d.Labels = ticketLabels(ticket, filed, current)
	requested, mine := false, false
	for _, l := range lines {
		v := LineView{ApprovalLine: l}
		if l.State == ApprovalRequested && ticket.State == StateAwaitingApproval {
			requested = true
			if !agent {
				_, v.MayDecide = mayDecide(current.Bundle, ticket, lines, &l, email, by.Principal.Subject)
			}
			mine = mine || v.MayDecide
		}
		d.Lines = append(d.Lines, v)
	}
	tasks, err := t.tasks(ctx, ticket.ID)
	if err != nil {
		return nil, err
	}
	if !d.Insider {
		for i := range tasks {
			tasks[i].HandoffText, tasks[i].ExternalURL, tasks[i].ResultNote = "", "", ""
		}
	}
	d.Tasks = append([]TicketTask{}, tasks...)
	for _, k := range tasks {
		if email == "" {
			continue
		}
		d.TaskActions[k.ID] = taskActions(current.Bundle, d.Type, ticket, k, email, by.Principal.Interactive)
	}
	if d.Comments, err = t.comments(ctx, ticket.ID, d.Insider); err != nil {
		return nil, err
	}
	if (mine || by.DeskAdmin) && d.Type != nil {
		if d.Duplicates, err = t.duplicates(ctx, ticket, d.Type, form); err != nil {
			return nil, err
		}
	}

	// Somebody whose address is held by another account reads, and does nothing.
	if !agent && email == "" {
		d.TaskActions = map[string][]string{}
		d.block(ActComment, ErrIdentityConflict.Error())
		return d, nil
	}
	if !agent {
		d.allow(ActComment)
		if !attachmentsClosed(ticket.State) {
			d.allow(ActAttach)
		}
	}
	if d.Insider {
		d.allow(ActCommentInternal)
	}
	if requested {
		switch {
		case mine && by.Principal.Interactive:
			d.allow(ActDecide)
		case mine || agent:
			d.block(ActDecide, ErrHumanOnly.Error())
		default:
			d.block(ActDecide, ErrNotEligible.Error())
		}
	}
	if _, err := NextTicketState(ticket.State, TicketCancel); agent {
		return d, nil
	} else if actsAsRequester(ticket, email) {
		if err == nil {
			d.allow(ActCancel)
		} else {
			d.block(ActCancel, ErrTransition.Error())
		}
	} else if err == nil {
		d.block(ActCancel, ErrNotAllowed.Error())
	}
	works := worksOn(current.Bundle, ticket, tasks, email)
	if ticket.State == StateResolved && (works || actsAsRequester(ticket, email)) {
		in, err := t.reopenable(ctx, ticket.ID)
		if err != nil {
			return nil, err
		}
		if in {
			d.allow(ActReopen)
		} else {
			d.block(ActReopen, ErrReopenClosed.Error())
		}
	}
	if works && working(ticket.State) {
		if slices.ContainsFunc(tasks, func(k TicketTask) bool { return !finished(k) }) {
			d.block(ActResolve, ErrTasksPending.Error())
		} else {
			d.allow(ActResolve)
		}
	}
	return d, nil
}

// answersInWords is the form of a ticket, in the order of its type.
func (b *Bundle) answersInWords(t *RequestType, form map[string]any) []Answer {
	out := []Answer{}
	for i := range t.Fields {
		f := &t.Fields[i]
		v, ok := form[f.Key]
		if !ok {
			continue
		}
		a := Answer{Key: f.Key, Kind: f.Kind, Label: f.Label, Value: v, Choices: []Choice{}, Currency: f.Currency}
		if f.Kind == "choice" || f.Kind == "multi_choice" {
			chosen, _ := v.([]any)
			if f.Kind == "choice" {
				chosen = []any{v}
			}
			for _, c := range b.offeredChoices(f) {
				if slices.Contains(chosen, any(c.Key)) {
					a.Choices = append(a.Choices, c)
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// maxDuplicates bounds how many duplicates are named.
const maxDuplicates = 10

// duplicates returns the tickets of the same type that ask for the same catalogue item for
// the same beneficiary, and were neither rejected nor cancelled. The item is the one the
// amount is read from: a type without one has no duplicates.
func (t *Tx) duplicates(ctx context.Context, ticket *Ticket, rt *RequestType, form map[string]any) ([]Duplicate, error) {
	i := slices.IndexFunc(rt.Fields, func(f Field) bool { return f.Key == rt.AmountFrom })
	if i < 0 || rt.Fields[i].Catalog == "" {
		return []Duplicate{}, nil
	}
	item, ok := form[rt.AmountFrom].(string)
	if !ok {
		return []Duplicate{}, nil
	}
	rows, err := t.tx.Query(ctx, `SELECT key, state, created_at FROM desk_tickets
		WHERE id <> $1 AND type_key = $2 AND state NOT IN ('rejected', 'cancelled') AND form->>$3::text = $4
			AND (requester_email = $5 OR ($5 = '' AND requester_email IS NULL AND requester_name = $6
				AND coalesce(arrival_date::text, '') = $7))
		ORDER BY created_at DESC, key DESC LIMIT $8`,
		ticket.ID, ticket.TypeKey, rt.AmountFrom, item, ticket.RequesterEmail, ticket.RequesterName, ticket.ArrivalDate,
		maxDuplicates)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Duplicate])
}
