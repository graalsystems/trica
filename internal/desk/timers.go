package desk

// What time does to a ticket (ADR 0082): reminders, the outcome of an approval left too
// long (never an approval), and the closing of what was resolved. The clock is the
// database's, and each timer is guarded by what it wrote, so that it fires once.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// deskSystem is who events name for what time did.
const deskSystem = "system:desk"

// closeAfterDays is how long a resolved ticket waits for its requester.
const closeAfterDays = 7

// What a type does with a line that passed its due date.
const (
	TimeoutEscalate = "escalate"
	TimeoutReject   = "reject"
	TimeoutWait     = "wait"
)

// Tick does everything that is due. One failure does not keep the rest from happening.
func (e *Engine) Tick(ctx context.Context) error {
	return errors.Join(
		e.each(ctx, `SELECT id::text, ''::text FROM desk_tickets
			WHERE state = 'resolved' AND resolved_at <= now() - make_interval(days => $1) ORDER BY resolved_at`,
			[]any{closeAfterDays}, e.autoClose),
		e.purgeUploads(ctx),
		e.each(ctx, `SELECT a.ticket_id::text, a.id::text FROM desk_approvals a JOIN desk_tickets t ON t.id = a.ticket_id
			WHERE a.state = 'requested' AND t.state = 'awaiting_approval' AND a.due_at IS NOT NULL AND (
				(a.reminded_at IS NULL AND now() >= a.requested_at + (a.due_at - a.requested_at) / 2)
				OR (now() >= a.due_at AND a.reminded_at < a.due_at))
			ORDER BY a.due_at`, nil, e.overdue),
		e.each(ctx, `SELECT k.ticket_id::text, k.id::text FROM desk_tasks k JOIN desk_tickets t ON t.id = k.ticket_id
			WHERE k.state IN ('open', 'waiting_external') AND t.state IN ('open', 'in_progress', 'on_hold')
				AND k.opened_at <= now() - interval '1 day'
				AND NOT EXISTS (SELECT 1 FROM desk_events v WHERE v.ticket_id = k.ticket_id AND v.kind = 'task.reminded'
					AND v.data->>'task' = k.id::text)
			ORDER BY k.opened_at`, nil, e.remindTask),
	)
}

// each runs a timer on what a query finds, one transaction each; the timer reads again
// what it acts on, under the write lock.
func (e *Engine) each(ctx context.Context, query string, args []any, fire func(context.Context, *Tx, *Ticket, string) error) error {
	rows, err := e.Store.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("desk: timers: %w", err)
	}
	type due struct{ Ticket, ID string }
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return fmt.Errorf("desk: timers: %w", err)
	}
	var errs []error
	for _, d := range found {
		if ctx.Err() != nil {
			break
		}
		if err := e.Store.Write(ctx, func(t *Tx) error {
			ticket, err := t.ticket(ctx, d.Ticket)
			if err != nil {
				return err
			}
			return fire(ctx, t, ticket, d.ID)
		}); err != nil {
			errs = append(errs, fmt.Errorf("desk: timers: ticket %s: %w", d.Ticket, err))
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) autoClose(ctx context.Context, t *Tx, ticket *Ticket, _ string) error {
	if ticket.State != StateResolved {
		return nil
	}
	_, err := t.move(ctx, ticket, TicketClose, deskSystem)
	return err
}

// overdue reminds the approvers of a line at half its delay and at its due date, where the
// type may instead hand it on or reject it.
func (e *Engine) overdue(ctx context.Context, t *Tx, ticket *Ticket, lineID string) error {
	lines, err := t.lines(ctx, ticket.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(lines, func(l ApprovalLine) bool { return l.ID == lineID })
	if i < 0 || lines[i].State != ApprovalRequested || ticket.State != StateAwaitingApproval {
		return nil
	}
	line := lines[i]
	var due, reminded bool
	if err := t.tx.QueryRow(ctx, `SELECT now() >= due_at, coalesce(reminded_at >= due_at, false) FROM desk_approvals
		WHERE id = $1`, line.ID).Scan(&due, &reminded); err != nil {
		return err
	}
	if reminded {
		return nil
	}
	if due {
		filed, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
		if err != nil {
			return err
		}
		timeout := ""
		if rt := filed.Bundle.requestType(ticket.TypeKey); rt != nil && line.Line <= len(rt.Approvals) {
			timeout = rt.Approvals[line.Line-1].OnTimeout
		}
		switch timeout {
		case TimeoutReject:
			return e.rejectLate(ctx, t, ticket, lines, line)
		case TimeoutEscalate:
			done, err := e.escalate(ctx, t, ticket, lines, line)
			if done || err != nil {
				return err
			}
		}
	}
	if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET reminded_at = now() WHERE id = $1`, line.ID); err != nil {
		return err
	}
	_, err = t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: deskSystem, Kind: "approval.reminded",
		Data: map[string]any{"approval": line.ID, "group": line.Group}})
	return err
}

func (e *Engine) rejectLate(ctx context.Context, t *Tx, ticket *Ticket, lines []ApprovalLine, line ApprovalLine) error {
	state, err := NextApprovalState(line.State, LineReject)
	if err != nil {
		return err
	}
	decided, err := t.decisionDigest(ctx, ticket)
	if err != nil {
		return err
	}
	if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET state = $2, holder = NULL, blocked = false, decided_at = now(),
		decided_by_actor = $3, form_digest = $4 WHERE id = $1`,
		line.ID, state, deskSystem, nullable(decided)); err != nil {
		return err
	}
	if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: deskSystem, Kind: "approval." + state,
		Data: map[string]any{"approval": line.ID, "group": line.Group, "stage": line.Stage, "timeout": true}}); err != nil {
		return err
	}
	return e.reject(ctx, t, ticket, lines, line.ID, deskSystem)
}

// escalate hands a line to the next of its fallbacks that holds somebody who may, with a
// new delay. It says false when there is none: the line then waits.
func (e *Engine) escalate(ctx context.Context, t *Tx, ticket *Ticket, lines []ApprovalLine, line ApprovalLine) (bool, error) {
	d, err := e.definitions(ctx, t.tx)
	if err != nil {
		return false, err
	}
	chain := line.chain()
	at := slices.Index(chain, line.Holder)
	if at < 0 {
		return false, nil
	}
	next, _ := d.Bundle.holder(chain[at+1:], excludedFrom(ticket, lines))
	if next == "" {
		return false, nil
	}
	if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET requested_at = now(), reminded_at = NULL,
		due_at = now() + make_interval(days => due_days) WHERE id = $1`, line.ID); err != nil {
		return false, err
	}
	if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: deskSystem, Kind: "approval.escalated",
		Data: map[string]any{"approval": line.ID, "from": line.Holder, "group": next, "skipped": at + 1}}); err != nil {
		return false, err
	}
	if err := e.settle(ctx, t, d.Bundle, ticket, deskSystem); err != nil {
		return false, err
	}
	return true, t.touch(ctx, ticket.ID)
}

// remindTask tells the group of a task, once, that it has been open for the days its type says.
func (e *Engine) remindTask(ctx context.Context, t *Tx, ticket *Ticket, taskID string) error {
	d, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
	if err != nil {
		return err
	}
	rt := d.Bundle.requestType(ticket.TypeKey)
	tasks, err := t.tasks(ctx, ticket.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(tasks, func(k TicketTask) bool { return k.ID == taskID })
	if rt == nil || i < 0 || tasks[i].Seq > len(rt.Tasks) {
		return nil
	}
	task := tasks[i]
	days := rt.Tasks[task.Seq-1].RemindAfterDays
	if days <= 0 || (task.State != TaskOpen && task.State != TaskWaitingExternal) {
		return nil
	}
	var due bool
	if err := t.tx.QueryRow(ctx, `SELECT now() >= opened_at + make_interval(days => $2) FROM desk_tasks WHERE id = $1`,
		task.ID, days).Scan(&due); err != nil || !due {
		return err
	}
	_, err = t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: deskSystem, Kind: "task.reminded",
		Data: map[string]any{"task": task.ID, "key": task.Key, "group": task.Group}})
	return err
}
