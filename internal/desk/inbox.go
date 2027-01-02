package desk

// The lists of the desk: the tickets somebody sees, and the approvals that wait for them.

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
)

// TicketFilter narrows a list of tickets.
type TicketFilter struct {
	// Mine keeps the tickets somebody asked for or filed.
	Mine bool
	// State, when set, keeps the tickets in it.
	State string
	// Object, when set, keeps the tickets whose answers hold this id in any field: a whole
	// value of the form, at any depth (the link from an object to its tickets, ADR 0085).
	Object string
}

// ticketStates are the states a list filters on.
var ticketStates = []string{StateAwaitingApproval, StateOpen, StateInProgress, StateOnHold, StateResolved, StateClosed,
	StateRejected, StateCancelled}

// ListTickets returns a page of the tickets somebody may see, newest first, with how many
// there are in all.
func (s *Store) ListTickets(ctx context.Context, by Viewer, f TicketFilter, limit, offset int) ([]Ticket, int, error) {
	email, subject, err := s.reader(ctx, by.Principal)
	if err != nil {
		return nil, 0, err
	}
	if f.State != "" && !slices.Contains(ticketStates, f.State) {
		return nil, 0, &InvalidForm{Errors: []FieldError{{Field: "state", Message: "is not a state of a ticket"}}}
	}
	where := ` FROM desk_tickets t WHERE ` + visibleTo + `
		AND (NOT $4::boolean OR t.requester_email = $1 OR t.filed_by_email = $1 OR t.filed_by_actor = $3)
		AND ($5 = '' OR t.state = $5)
		AND ($6 = '' OR jsonb_path_exists(t.form, '$.** ? (@ == $id)', jsonb_build_object('id', $6::text)))`
	var total int
	if err := s.DB.Pool.QueryRow(ctx, `SELECT count(*)`+where, email, by.DeskAdmin, subject, f.Mine, f.State, f.Object).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+ticketCols+where+`
		ORDER BY t.created_at DESC, t.key DESC LIMIT $7 OFFSET $8`, email, by.DeskAdmin, subject, f.Mine, f.State, f.Object, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Ticket, error) {
		t, err := scanTicket(row)
		if err != nil {
			return Ticket{}, err
		}
		return *t, nil
	})
	return got, total, err
}

// maxInbox bounds an inbox: whoever has more waiting sees the oldest.
const maxInbox = 200

// Waiting is one approval line that waits for somebody.
type Waiting struct {
	Ticket     *Ticket
	Type       *RequestType
	Labels     Labels
	Line       ApprovalLine
	Duplicates []Duplicate
}

// Inbox returns the approval lines that by may decide now, oldest ticket first.
func (e *Engine) Inbox(ctx context.Context, by Viewer) ([]Waiting, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	out := []Waiting{}
	err = e.Store.read(ctx, func(t *Tx) error {
		out = []Waiting{}
		rows, err := t.tx.Query(ctx, `SELECT t.id::text FROM desk_tickets t WHERE t.state = 'awaiting_approval'
			AND EXISTS (SELECT 1 FROM desk_approvals a JOIN desk_group_members m ON m.group_name = a.holder
				WHERE a.ticket_id = t.id AND a.state = 'requested' AND m.kind = 'person' AND m.member = $1)
			ORDER BY t.created_at, t.key LIMIT $2`, email, maxInbox)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(ids) == 0 {
			return err
		}
		current, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			ticket, err := t.ticket(ctx, id)
			if err != nil {
				return err
			}
			lines, err := t.lines(ctx, id)
			if err != nil {
				return err
			}
			for _, l := range lines {
				if l.State != ApprovalRequested {
					continue
				}
				if _, ok := mayDecide(current.Bundle, ticket, lines, &l, email, by.Principal.Subject); !ok {
					continue
				}
				w := Waiting{Ticket: ticket, Line: l, Duplicates: []Duplicate{}}
				filed, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
				if err != nil {
					return err
				}
				w.Labels = ticketLabels(ticket, filed, current)
				if w.Type = filed.Bundle.requestType(ticket.TypeKey); w.Type != nil && len(ticket.Form) > 0 {
					form, err := t.filedForm(ctx, ticket)
					if err != nil {
						return err
					}
					if w.Duplicates, err = t.duplicates(ctx, ticket, w.Type, form); err != nil {
						return err
					}
				}
				out = append(out, w)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Membership returns the groups of the definitions in force somebody is in, sorted, and
// ErrIdentityConflict when their address is held by another account.
func (e *Engine) Membership(ctx context.Context, p *auth.Principal) ([]string, error) {
	email, err := e.Store.identify(ctx, p)
	if err != nil {
		return nil, err
	}
	rows, err := e.Store.DB.Pool.Query(ctx, `SELECT group_name FROM desk_group_members
		WHERE kind = 'person' AND member = $1 ORDER BY group_name COLLATE "C"`, email)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
