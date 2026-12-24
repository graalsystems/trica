package desk

// Who sees a ticket (ADR 0074). There is one rule, written once, in SQL: a list and a
// single ticket cannot disagree. A ticket somebody may not see does not exist for them.

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

// Viewer is a caller as the desk reads and writes for them.
type Viewer struct {
	Principal *auth.Principal
	// DeskAdmin says the policy gives the principal desk.admin: they see every ticket.
	DeskAdmin bool
}

// visibleTo is the visibility predicate, over desk_tickets as t, the verified address as $1
// desk.admin as $2 and the subject as $3. Somebody sees a ticket when they are its requester
// or its filer, by address or by subject,
// when they decided one of its lines, when they are a desk administrator, or when they are
// a member of: the group that holds a line being asked for, the group of one of its tasks,
// the group that handles the ticket, or a group that watches its type. Memberships and
// watchers are those of the definitions in force.
const visibleTo = `($2::boolean
	OR t.requester_email = $1
	OR t.filed_by_email = $1
	OR t.filed_by_actor = $3
	OR EXISTS (SELECT 1 FROM desk_approvals a WHERE a.ticket_id = t.id AND a.decided_by_email = $1)
	OR EXISTS (SELECT 1 FROM desk_group_members m WHERE m.kind = 'person' AND m.member = $1 AND m.group_name IN (
		SELECT a.holder FROM desk_approvals a WHERE a.ticket_id = t.id
		UNION ALL SELECT k.group_name FROM desk_tasks k WHERE k.ticket_id = t.id
		UNION ALL SELECT t.group_name
		UNION ALL SELECT w.group_name FROM desk_type_watchers w WHERE w.type_key = t.type_key)))`

const seenTicket = `SELECT ` + ticketCols + ` FROM desk_tickets t WHERE t.id = $4 AND ` + visibleTo

// TicketFor returns a ticket somebody may see, store.ErrNotFound for any other, whether it
// exists or not.
func (s *Store) TicketFor(ctx context.Context, id string, by Viewer) (*Ticket, error) {
	email, subject, err := s.reader(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(id) {
		return nil, store.ErrNotFound
	}
	return scanTicket(s.DB.Pool.QueryRow(ctx, seenTicket, email, by.DeskAdmin, subject, id))
}

// TicketsFor returns the tickets somebody may see, newest first, at most limit of them.
func (s *Store) TicketsFor(ctx context.Context, by Viewer, limit int) ([]Ticket, error) {
	email, subject, err := s.reader(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+ticketCols+` FROM desk_tickets t WHERE `+visibleTo+`
		ORDER BY t.created_at DESC, t.key DESC LIMIT $4`, email, by.DeskAdmin, subject, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Ticket, error) {
		got, err := scanTicket(row)
		if err != nil {
			return Ticket{}, err
		}
		return *got, nil
	})
}

// seen is TicketFor inside a write, for somebody whose address is theirs.
func (t *Tx) seen(ctx context.Context, id, email string, admin bool) (*Ticket, error) {
	return t.seenBy(ctx, id, email, "", admin)
}

func (t *Tx) seenBy(ctx context.Context, id, email, subject string, admin bool) (*Ticket, error) {
	return scanTicket(t.tx.QueryRow(ctx, seenTicket, email, admin, subject, id))
}
