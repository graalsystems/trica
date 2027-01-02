package desk

// The work of a ticket (ADR 0074): the tasks its type declares, created when it opens,
// done by the groups they name; and the cancellation that ends it all.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
)

// Kinds of a task.
const (
	TaskInternal = "internal"
	TaskExternal = "external"
)

// TicketTask is one piece of work of a ticket, as stored.
type TicketTask struct {
	ID string
	// Seq is the position of the task in its type, from 1: the order to show them in.
	Seq int
	// Key names the task in the definitions of the ticket's revision.
	Key  string
	Kind string
	// Group does the task, or follows it up when a provider does.
	Group    string
	Provider string
	State    string
	// ExternalRef and ExternalURL are how the provider knows the task.
	ExternalRef string
	ExternalURL string
	// HandoffText is what was handed to the provider.
	HandoffText string
	ResultNote  string
	OpenedAt    *time.Time
	HandedAt    *time.Time
	DoneAt      *time.Time
	DoneByActor string
}

const taskCols = `id::text, seq, key, kind, coalesce(group_name, ''), coalesce(provider, ''), state,
	coalesce(external_ref, ''), coalesce(external_url, ''), coalesce(handoff_text, ''), coalesce(result_note, ''),
	opened_at, handed_at, done_at, coalesce(done_by_actor, '')`

func scanTask(row pgx.CollectableRow) (TicketTask, error) {
	var k TicketTask
	err := row.Scan(&k.ID, &k.Seq, &k.Key, &k.Kind, &k.Group, &k.Provider, &k.State, &k.ExternalRef, &k.ExternalURL,
		&k.HandoffText, &k.ResultNote, &k.OpenedAt, &k.HandedAt, &k.DoneAt, &k.DoneByActor)
	return k, err
}

const tasksOfTicket = `SELECT ` + taskCols + ` FROM desk_tasks WHERE ticket_id = $1 ORDER BY seq`

// Tasks returns the tasks of a ticket, in order. It does not check who asks.
func (s *Store) Tasks(ctx context.Context, ticketID string) ([]TicketTask, error) {
	rows, err := s.DB.Pool.Query(ctx, tasksOfTicket, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanTask)
}

func (t *Tx) tasks(ctx context.Context, ticketID string) ([]TicketTask, error) {
	rows, err := t.tx.Query(ctx, tasksOfTicket, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanTask)
}

// requestType returns a type of a set of definitions, nil when it has none of that key.
func (b *Bundle) requestType(key string) *RequestType {
	for i := range b.Types {
		if b.Types[i].Key == key {
			return &b.Types[i]
		}
	}
	return nil
}

// open is what happens to a ticket that just became open: the tasks its type declares are
// created, then the hook runs.
func (e *Engine) open(ctx context.Context, t *Tx, ticket *Ticket, actor string) error {
	if err := e.createTasks(ctx, t, ticket, actor); err != nil {
		return err
	}
	if e.Opened == nil {
		return nil
	}
	return e.Opened(ctx, t, ticket)
}

// createTasks creates the tasks of a ticket, open, in the order the type declares them.
// Both the type and the conditions are those of the revision the ticket was filed under,
// read against the form as filed: what was approved is what is done.
func (e *Engine) createTasks(ctx context.Context, t *Tx, ticket *Ticket, actor string) error {
	d, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
	if err != nil {
		return err
	}
	rt := d.Bundle.requestType(ticket.TypeKey)
	if rt == nil {
		return fmt.Errorf("desk: %s: revision %d has no type %s", ticket.Key, ticket.DefinitionRevision, ticket.TypeKey)
	}
	if len(rt.Tasks) == 0 {
		return nil
	}
	form, err := t.filedForm(ctx, ticket)
	if err != nil {
		return err
	}
	f, err := d.Bundle.refill(rt, form)
	if err != nil {
		return fmt.Errorf("desk: form of %s against revision %d: %w", ticket.Key, ticket.DefinitionRevision, err)
	}
	for i, task := range rt.Tasks {
		if task.When != nil && !task.When.Holds(f.answers) {
			continue
		}
		state, err := NextTaskState(TaskPending, WorkOpen)
		if err != nil {
			return err
		}
		var id string
		if err := t.tx.QueryRow(ctx, `INSERT INTO desk_tasks (ticket_id, seq, key, kind, group_name, provider, state, opened_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now()) RETURNING id::text`,
			ticket.ID, i+1, task.Key, task.Kind, task.Group, nullable(task.Provider), state).Scan(&id); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "task." + state,
			Data: map[string]any{"task": id, "key": task.Key, "group": task.Group, "seq": i + 1}}); err != nil {
			return err
		}
	}
	return nil
}

// CompleteTask records that a task is done, with an optional note. Only a person of the
// task's group, as the definitions in force have it, may. The last task done resolves the
// ticket.
func (e *Engine) CompleteTask(ctx context.Context, ticketID, taskID, note string, by Viewer) (*Ticket, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	note, err = cleanText(note, maxReason, true)
	if err != nil {
		return nil, &InvalidForm{Errors: []FieldError{{Field: "note", Message: err.Error()}}}
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(taskID) {
		return nil, store.ErrNotFound
	}
	actor := by.Principal.Subject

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
		i := slices.IndexFunc(tasks, func(k TicketTask) bool { return k.ID == taskID })
		if i < 0 {
			return store.ErrNotFound
		}
		task := tasks[i]
		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		if !d.Bundle.people(task.Group)[email] {
			return ErrNotAllowed
		}
		// The work of a ticket moves while the ticket is being worked on only.
		switch ticket.State {
		case StateOpen, StateInProgress, StateOnHold:
		default:
			return fmt.Errorf("%w: a ticket in state %q takes no work", ErrTransition, ticket.State)
		}
		state, err := NextTaskState(task.State, WorkDone)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_tasks SET state = $2, result_note = $3, done_at = now(), done_by_actor = $4
			WHERE id = $1`, task.ID, state, nullable(note), actor); err != nil {
			return err
		}
		// Done by other means: it is not to be delivered any more.
		if err := t.dropDelivery(ctx, task.ID); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "task." + state,
			Data: map[string]any{"task": task.ID, "key": task.Key, "from": task.State, "note_length": len(note)}}); err != nil {
			return err
		}
		tasks[i].State = state
		if slices.ContainsFunc(tasks, func(k TicketTask) bool { return k.State != TaskDone && k.State != TaskCancelled }) {
			// The ticket changed all the same: who read it before is told.
			if err := t.touch(ctx, ticket.ID); err != nil {
				return err
			}
		} else if _, err := t.move(ctx, ticket, TicketResolve, actor); err != nil {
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

// Cancel withdraws a ticket: its approval lines and its tasks still open are cancelled with
// it. Only its requester may, or its filer while the requester is a future colleague who
// has no address.
func (e *Engine) Cancel(ctx context.Context, ticketID string, by Viewer) (*Ticket, error) {
	// A token exchanged for a person is a program acting for them: it withdraws nothing.
	if by.Principal != nil && by.Principal.Delegated {
		return nil, ErrHumanOnly
	}
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(ticketID) {
		return nil, store.ErrNotFound
	}
	actor := by.Principal.Subject

	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		ticket, err := t.seen(ctx, ticketID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		if !actsAsRequester(ticket, email) {
			return ErrNotAllowed
		}
		lines, err := t.lines(ctx, ticket.ID)
		if err != nil {
			return err
		}
		if err := t.cancelLines(ctx, lines, ""); err != nil {
			return err
		}
		if err := t.cancelTasks(ctx, ticket.ID, actor); err != nil {
			return err
		}
		if _, err := t.move(ctx, ticket, TicketCancel, actor); err != nil {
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

// cancelTasks cancels the tasks of a ticket that are not finished. The event of each keeps
// the state it was in: one that was with a provider has to be withdrawn there too.
func (t *Tx) cancelTasks(ctx context.Context, ticketID, actor string) error {
	tasks, err := t.tasks(ctx, ticketID)
	if err != nil {
		return err
	}
	for _, k := range tasks {
		if k.State == TaskDone || k.State == TaskCancelled {
			continue
		}
		state, err := NextTaskState(k.State, WorkCancel)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_tasks SET state = $2 WHERE id = $1`, k.ID, state); err != nil {
			return err
		}
		if err := t.dropDelivery(ctx, k.ID); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticketID, Actor: actor, Kind: "task." + state,
			Data: map[string]any{"task": k.ID, "key": k.Key, "from": k.State}}); err != nil {
			return err
		}
	}
	return nil
}

// touch tells that a ticket changed although its state did not.
func (t *Tx) touch(ctx context.Context, ticketID string) error {
	_, err := t.tx.Exec(ctx, `UPDATE desk_tickets SET version = version + 1, updated_at = now() WHERE id = $1`, ticketID)
	return err
}
