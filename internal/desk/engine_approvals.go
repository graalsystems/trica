package desk

// The approval lines of a ticket: which are asked for, and which group holds each.

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// ApprovalLine is one line of the approval plan of a ticket. Lines of one stage run side
// by side, a higher stage runs after.
type ApprovalLine struct {
	ID    string
	Stage int
	// Line numbers the line in its type, from 1.
	Line  int
	Group string
	// Fallback lists, in order, the groups that decide when nobody before them may.
	Fallback []string
	State    string
	// Holder is the group that decides now; "" when the line is not requested or blocked.
	Holder  string
	Blocked bool
	// DueDays is the delay the type gives the line, counted from the day it is asked for.
	DueDays        int
	RequestedAt    *time.Time
	DueAt          *time.Time
	DecidedAt      *time.Time
	DecidedByActor string
	DecidedByEmail string
	DecidedByName  string
	Comment        string
	FormDigest     string
}

// chain is the groups of a line, in the order they serve.
func (l *ApprovalLine) chain() []string { return append([]string{l.Group}, l.Fallback...) }

func sortLines(lines []ApprovalLine) {
	slices.SortFunc(lines, func(a, b ApprovalLine) int {
		return cmp.Or(cmp.Compare(a.Stage, b.Stage), cmp.Compare(a.Line, b.Line))
	})
}

const lineCols = `id::text, stage, line, group_name, fallback, due_days, state, coalesce(holder, ''), blocked,
	requested_at, due_at, decided_at, coalesce(decided_by_actor, ''), coalesce(decided_by_email, ''),
	coalesce(decided_by_name, ''), coalesce(comment, ''), coalesce(form_digest, '')`

func scanLine(row pgx.CollectableRow) (ApprovalLine, error) {
	var l ApprovalLine
	err := row.Scan(&l.ID, &l.Stage, &l.Line, &l.Group, &l.Fallback, &l.DueDays, &l.State, &l.Holder, &l.Blocked,
		&l.RequestedAt, &l.DueAt, &l.DecidedAt, &l.DecidedByActor, &l.DecidedByEmail, &l.DecidedByName,
		&l.Comment, &l.FormDigest)
	return l, err
}

const linesOfTicket = `SELECT ` + lineCols + ` FROM desk_approvals WHERE ticket_id = $1 ORDER BY stage, line`

// Approvals returns the approval lines of a ticket, by stage. It does not check who asks.
func (s *Store) Approvals(ctx context.Context, ticketID string) ([]ApprovalLine, error) {
	rows, err := s.DB.Pool.Query(ctx, linesOfTicket, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanLine)
}

func (t *Tx) lines(ctx context.Context, ticketID string) ([]ApprovalLine, error) {
	rows, err := t.tx.Query(ctx, linesOfTicket, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanLine)
}

// addLines stores the lines of a new ticket, all pending, with their delay.
func (t *Tx) addLines(ctx context.Context, ticketID string, lines []ApprovalLine) error {
	for _, l := range lines {
		if _, err := t.tx.Exec(ctx, `INSERT INTO desk_approvals (ticket_id, stage, line, group_name, fallback, state, due_days)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			ticketID, l.Stage, l.Line, l.Group, append([]string{}, l.Fallback...), l.State, l.DueDays); err != nil {
			return err
		}
	}
	return nil
}

// settle brings the lines of a ticket that awaits approval up to date: it asks for the
// next stage once nothing is being asked, and says who holds each requested line, among
// the people of the definitions b. actor is who caused it.
func (e *Engine) settle(ctx context.Context, t *Tx, b *Bundle, ticket *Ticket, actor string) error {
	lines, err := t.lines(ctx, ticket.ID)
	if err != nil {
		return err
	}
	stage := 0
	if !slices.ContainsFunc(lines, func(l ApprovalLine) bool { return l.State == ApprovalRequested }) {
		for _, l := range lines {
			if l.State == ApprovalPending && (stage == 0 || l.Stage < stage) {
				stage = l.Stage
			}
		}
	}
	// Neither the requester, the filer nor who decided a line decides another.
	excluded := map[string]bool{ticket.RequesterEmail: true, ticket.FiledByEmail: true}
	for _, l := range lines {
		excluded[l.DecidedByEmail] = true
	}
	for _, l := range lines {
		asked := l.State == ApprovalPending && l.Stage == stage
		if !asked && l.State != ApprovalRequested {
			continue
		}
		holder, _ := b.holder(l.chain(), excluded)
		if asked {
			if l.State, err = NextApprovalState(l.State, LineRequest); err != nil {
				return err
			}
			if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET state = $2, requested_at = now(),
				due_at = CASE WHEN due_days > 0 THEN now() + make_interval(days => due_days) END WHERE id = $1`,
				l.ID, l.State); err != nil {
				return err
			}
			if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "approval.requested",
				Data: map[string]any{"approval": l.ID, "group": l.Group, "stage": l.Stage}}); err != nil {
				return err
			}
		}
		blocked := holder == ""
		if holder == l.Holder && blocked == l.Blocked {
			continue
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET holder = $2, blocked = $3 WHERE id = $1`,
			l.ID, nullable(holder), blocked); err != nil {
			return err
		}
		was := l.Blocked
		l.Holder, l.Blocked = holder, blocked
		kind := ""
		switch {
		case blocked && !was:
			kind = "approval.blocked"
		case was && !blocked:
			kind = "approval.unblocked"
		default:
			continue
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: kind,
			Data: map[string]any{"approval": l.ID, "group": l.Group}}); err != nil {
			return err
		}
		if blocked && e.Blocked != nil {
			if err := e.Blocked(ctx, t, ticket, l); err != nil {
				return err
			}
		}
	}
	return nil
}
