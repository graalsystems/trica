package desk

// What handling a ticket adds to its tasks (ADR 0074): the queue of the work, reopening
// and resolving again, and moving an approval line nobody can decide.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
)

// reopenWindow is how long after its resolution a ticket may be reopened.
const reopenWindow = 7 * 24 * time.Hour

var (
	// ErrReopenClosed says the ticket was resolved too long ago to be reopened.
	ErrReopenClosed = errors.New("reopen-window-closed")
	// ErrTasksPending says a ticket with unfinished work cannot be resolved.
	ErrTasksPending = errors.New("tasks-pending")
)

// Things somebody may do on a ticket or on one of its tasks, beyond those of view.go.
const (
	ActReopen       = "reopen"
	ActResolve      = "resolve"
	ActComplete     = "complete"
	ActSend         = "send"
	ActSetReference = "set_reference"
)

// worksOn says whether somebody does the work of a ticket: a member of the group that
// handles it or of the group of one of its tasks, in the definitions in force.
func worksOn(b *Bundle, ticket *Ticket, tasks []TicketTask, email string) bool {
	if ticket.Group != "" && b.people(ticket.Group)[email] {
		return true
	}
	return slices.ContainsFunc(tasks, func(k TicketTask) bool { return b.people(k.Group)[email] })
}

// working says whether the work of a ticket moves in this state.
func working(state string) bool {
	return state == StateOpen || state == StateInProgress || state == StateOnHold
}

func finished(k TicketTask) bool { return k.State == TaskDone || k.State == TaskCancelled }

// taskActions is what somebody may do now on a task of a ticket, by the same rules as
// CompleteTask, Send and SetReference.
func taskActions(b *Bundle, filed *RequestType, ticket *Ticket, k TicketTask, email string, interactive bool) []string {
	out := []string{}
	if !working(ticket.State) || finished(k) {
		return out
	}
	member := b.people(k.Group)[email]
	if member {
		out = append(out, ActComplete)
	}
	if k.Kind != TaskExternal {
		return out
	}
	mayHandOver := member
	if filed != nil && k.Seq <= len(filed.Tasks) && filed.Tasks[k.Seq-1].Send == SendOnFiling {
		mayHandOver = mayHandOver || ticket.RequesterEmail == email || ticket.FiledByEmail == email
	}
	switch {
	case !mayHandOver:
	case k.State == TaskOpen && interactive:
		out = append(out, ActSend)
	case k.State == TaskWaitingExternal:
		out = append(out, ActSetReference)
	}
	return out
}

// reopenable says whether a resolved ticket is still within the reopen window.
func (t *Tx) reopenable(ctx context.Context, ticketID string) (bool, error) {
	var in bool
	err := t.tx.QueryRow(ctx, `SELECT coalesce(resolved_at > now() - make_interval(secs => $2), false)
		FROM desk_tickets WHERE id = $1`, ticketID, reopenWindow.Seconds()).Scan(&in)
	return in, err
}

// Reopen puts a resolved ticket back in progress, within 7 days of its resolution, with an
// optional public comment. Its requester, or who works it, may.
func (e *Engine) Reopen(ctx context.Context, ticketID, comment string, by Viewer) (*Ticket, error) {
	return e.turn(ctx, ticketID, comment, by, func(ctx context.Context, t *Tx, b *Bundle, ticket *Ticket, tasks []TicketTask, email string) (Trigger, error) {
		if !actsAsRequester(ticket, email) && !worksOn(b, ticket, tasks, email) {
			return "", ErrNotAllowed
		}
		if _, err := NextTicketState(ticket.State, TicketReopen); err != nil {
			return "", err
		}
		in, err := t.reopenable(ctx, ticket.ID)
		if err != nil {
			return "", err
		}
		if !in {
			return "", ErrReopenClosed
		}
		return TicketReopen, nil
	})
}

// Resolve ends the work of a ticket whose tasks are all finished, with an optional public
// comment: a reopened ticket has no task left whose completion would resolve it. Who works
// the ticket may.
func (e *Engine) Resolve(ctx context.Context, ticketID, comment string, by Viewer) (*Ticket, error) {
	return e.turn(ctx, ticketID, comment, by, func(_ context.Context, _ *Tx, b *Bundle, ticket *Ticket, tasks []TicketTask, email string) (Trigger, error) {
		if !worksOn(b, ticket, tasks, email) {
			return "", ErrNotAllowed
		}
		if _, err := NextTicketState(ticket.State, TicketResolve); err != nil {
			return "", err
		}
		if slices.ContainsFunc(tasks, func(k TicketTask) bool { return !finished(k) }) {
			return "", ErrTasksPending
		}
		return TicketResolve, nil
	})
}

// turn moves a ticket its caller sees, as decide says, with their public comment.
func (e *Engine) turn(ctx context.Context, ticketID, comment string, by Viewer,
	decide func(context.Context, *Tx, *Bundle, *Ticket, []TicketTask, string) (Trigger, error)) (*Ticket, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	comment, err = cleanText(comment, maxComment, true)
	if err != nil {
		return nil, &InvalidForm{Errors: []FieldError{{Field: "comment", Message: err.Error()}}}
	}
	if !uuidPattern.MatchString(ticketID) {
		return nil, store.ErrNotFound
	}
	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		ticket, err := t.seen(ctx, ticketID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		tasks, err := t.tasks(ctx, ticket.ID)
		if err != nil {
			return err
		}
		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		trigger, err := decide(ctx, t, d.Bundle, ticket, tasks, email)
		if err != nil {
			return err
		}
		if comment != "" {
			if _, err := t.addComment(ctx, ticket.ID, CommentPublic, comment, "", by, email); err != nil {
				return err
			}
		}
		out, err = t.move(ctx, ticket, trigger, by.Principal.Subject)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Reassign moves a requested approval line to another declared group, by a signed-in desk
// administrator who is neither the requester nor the filer, with a reason kept as an
// internal note. It decides nothing: a member of that group does.
func (e *Engine) Reassign(ctx context.Context, ticketID, lineID, group, reason string, by Viewer) (*Ticket, error) {
	if by.Principal == nil || !by.Principal.Interactive {
		return nil, ErrHumanOnly
	}
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !by.DeskAdmin {
		return nil, ErrNotAllowed
	}
	reason, err = cleanText(reason, maxReason, true)
	switch {
	case err != nil:
		return nil, &InvalidForm{Errors: []FieldError{{Field: "reason", Message: err.Error()}}}
	case reason == "":
		return nil, &InvalidForm{Errors: []FieldError{{Field: "reason", Message: "is required"}}}
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(lineID) {
		return nil, store.ErrNotFound
	}
	actor := by.Principal.Subject

	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		ticket, err := t.seen(ctx, ticketID, email, true)
		if err != nil {
			return err
		}
		if ticket.RequesterEmail == email || ticket.FiledByEmail == email || ticket.FiledByActor == actor {
			return ErrNotEligible
		}
		lines, err := t.lines(ctx, ticket.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(lines, func(l ApprovalLine) bool { return l.ID == lineID })
		if i < 0 {
			return store.ErrNotFound
		}
		line := lines[i]
		switch line.State {
		case ApprovalRequested:
		case ApprovalPending:
			return ErrNotRequested
		default:
			return ErrAlreadyDecided
		}
		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		if _, ok := d.Bundle.Groups[group]; !ok || group == line.Group {
			return &InvalidForm{Errors: []FieldError{{Field: "group", Message: "is not another group of the definitions"}}}
		}
		if holder, _ := d.Bundle.holder([]string{group}, excludedFrom(ticket, lines)); holder == "" {
			return &InvalidForm{Errors: []FieldError{{Field: "group", Message: "has nobody who may decide this line"}}}
		}
		fallback := slices.DeleteFunc(slices.Clone(line.Fallback), func(g string) bool { return g == group })
		if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET group_name = $2, fallback = $3 WHERE id = $1`,
			line.ID, group, append([]string{}, fallback...)); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "approval.reassigned",
			Data: map[string]any{"approval": line.ID, "from": line.Group, "group": group}}); err != nil {
			return err
		}
		if _, err := t.addComment(ctx, ticket.ID, CommentInternal, reason, "", by, email); err != nil {
			return err
		}
		if err := e.settle(ctx, t, d.Bundle, ticket, actor); err != nil {
			return err
		}
		if err := t.touch(ctx, ticket.ID); err != nil {
			return err
		}
		out, err = t.ticket(ctx, ticket.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Work is one unfinished task that waits for somebody.
type Work struct {
	Ticket  *Ticket
	Type    *RequestType // in the revision the ticket was filed under
	Task    TicketTask
	Actions []string
	Labels  Labels
}

// maxQueue bounds a work queue: whoever has more waiting sees the oldest.
const maxQueue = 200

// Queue returns the unfinished tasks of the groups by is in, on the tickets being worked
// on, oldest ticket first.
func (e *Engine) Queue(ctx context.Context, by Viewer) ([]Work, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	out := []Work{}
	err = e.Store.read(ctx, func(t *Tx) error {
		out = []Work{}
		rows, err := t.tx.Query(ctx, `SELECT k.id::text, k.ticket_id::text FROM desk_tasks k
			JOIN desk_tickets t ON t.id = k.ticket_id
			WHERE t.state IN ('open', 'in_progress', 'on_hold') AND k.state IN ('open', 'waiting_external')
				AND EXISTS (SELECT 1 FROM desk_group_members m
					WHERE m.group_name = k.group_name AND m.kind = 'person' AND m.member = $1)
			ORDER BY t.created_at, t.key, k.seq LIMIT $2`, email, maxQueue)
		if err != nil {
			return err
		}
		type ref struct{ Task, Ticket string }
		refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ref])
		if err != nil || len(refs) == 0 {
			return err
		}
		current, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		for _, r := range refs {
			ticket, err := t.ticket(ctx, r.Ticket)
			if err != nil {
				return err
			}
			tasks, err := t.tasks(ctx, r.Ticket)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(tasks, func(k TicketTask) bool { return k.ID == r.Task })
			if i < 0 {
				continue
			}
			filed, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
			if err != nil {
				return err
			}
			w := Work{Ticket: ticket, Type: filed.Bundle.requestType(ticket.TypeKey), Task: tasks[i],
				Labels: ticketLabels(ticket, filed, current)}
			w.Actions = taskActions(current.Bundle, w.Type, ticket, w.Task, email, by.Principal.Interactive)
			out = append(out, w)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
