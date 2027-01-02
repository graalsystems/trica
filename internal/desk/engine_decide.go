package desk

// The decision of an approval line (ADR 0074): the act of a signed-in person who holds
// the line when they take it, neither for themself nor twice on one ticket.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

var (
	// ErrNotEligible says the caller is not who may decide this line: not in the group that
	// holds it, or the requester, the filer, or somebody who decided another line.
	ErrNotEligible = errors.New("not-eligible")
	// ErrAlreadyDecided says the line has its decision, or was cancelled with its ticket.
	ErrAlreadyDecided = errors.New("already-decided")
	// ErrNotRequested says the stage of the line is not reached yet.
	ErrNotRequested = errors.New("not-requested")
)

// Verdict is what a person decides.
type Verdict string

// The verdicts. There is no third one, and none is ever taken by a delay.
const (
	Approve Verdict = "approve"
	Reject  Verdict = "reject"
)

// maxReason is the length of the reason given with a decision, in characters.
const maxReason = 2000

// keyOfTicket is the form of a ticket key.
var keyOfTicket = regexp.MustCompile(`^(REQ|INC)-[0-9]{6,}$`)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}$`)

// Decide records the decision of p on a line of a ticket, and moves the ticket: rejected
// when one line is, open when all are approved, and the next stage asked for when one is
// complete. A rejection needs a reason. Who may decide is worked out now, from the groups
// of the definitions in force and the verified address of p. It does not say whether p may
// see the ticket: that is the caller's.
func (e *Engine) Decide(ctx context.Context, ticketID, lineID string, v Verdict, reason string, p *auth.Principal) (*Ticket, error) {
	return e.DecideRead(ctx, ticketID, lineID, v, reason, "", p)
}

// DecideRead is Decide for an approver who says what they read: digest is the
// approval digest of the ticket they were shown (Details.ApprovalDigest). When it is not
// what would be decided on now, because an attachment came since, nothing is recorded and the
// error is ErrDecisionChanged. An empty digest decides on whatever there is.
func (e *Engine) DecideRead(ctx context.Context, ticketID, lineID string, v Verdict, reason, digest string, p *auth.Principal) (*Ticket, error) {
	if p == nil || !p.Interactive {
		return nil, ErrHumanOnly
	}
	email, err := e.Store.identify(ctx, p)
	if err != nil {
		return nil, err
	}
	reason, err = cleanText(reason, maxReason, true)
	bad := &InvalidForm{}
	switch {
	case v != Approve && v != Reject:
		bad.add("verdict", "is approve or reject")
	case err != nil:
		bad.add("reason", "%s", err)
	case v == Reject && reason == "":
		bad.add("reason", "is required to reject")
	}
	if len(bad.Errors) > 0 {
		return nil, bad
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(lineID) {
		return nil, store.ErrNotFound
	}

	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		ticket, err := t.ticket(ctx, ticketID)
		if err != nil {
			return err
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
		if _, err := NextTicketState(ticket.State, TicketApproved); err != nil {
			return err
		}

		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		holder, ok := mayDecide(d.Bundle, ticket, lines, &line, email, p.Subject)
		if !ok {
			return ErrNotEligible
		}
		if _, err := t.filedForm(ctx, ticket); err != nil {
			return err
		}
		// Worked out here, under the lock, from the attachments as they are now.
		decided, err := t.decisionDigest(ctx, ticket)
		if err != nil {
			return err
		}
		if digest != "" && digest != decided {
			return ErrDecisionChanged
		}

		trigger := LineApprove
		if v == Reject {
			trigger = LineReject
		}
		state, err := NextApprovalState(line.State, trigger)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET state = $2, holder = NULL, blocked = false,
			decided_at = clock_timestamp(), decided_by_actor = $3, decided_by_email = $4, decided_by_name = $5, comment = $6,
			form_digest = $7 WHERE id = $1`,
			line.ID, state, p.Subject, email, nullable(p.Name), nullable(reason), nullable(decided)); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: p.Subject, Kind: "approval." + state,
			Data: map[string]any{"approval": line.ID, "group": line.Group, "holder": holder, "stage": line.Stage}}); err != nil {
			return err
		}

		if v == Reject {
			err = e.reject(ctx, t, ticket, lines, line.ID, p.Subject)
		} else {
			err = e.advance(ctx, t, d.Bundle, ticket, p.Subject)
		}
		if err != nil {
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

// mayDecide says whether somebody may decide a requested line, and the group they do it
// as: the first of the line's group and fallbacks that holds anybody who may.
func mayDecide(b *Bundle, ticket *Ticket, lines []ApprovalLine, line *ApprovalLine, email, subject string) (string, bool) {
	// The address is how groups name people; the subject also catches the same account
	// under an address it did not have when it filed or decided.
	// The requester's subject is only known when they filed, so the filer's stands for both.
	if subject == ticket.FiledByActor ||
		slices.ContainsFunc(lines, func(l ApprovalLine) bool { return l.DecidedByActor == subject }) {
		return "", false
	}
	excluded := excludedFrom(ticket, lines)
	holder, people := b.holderOf(line, excluded)
	return holder, slices.Contains(people, email)
}

// excludedFrom is who may decide no line of a ticket: its requester, its filer and who
// decided one already.
func excludedFrom(ticket *Ticket, lines []ApprovalLine) map[string]bool {
	out := map[string]bool{ticket.RequesterEmail: true, ticket.FiledByEmail: true}
	for _, l := range lines {
		out[l.DecidedByEmail] = true
	}
	return out
}

// filedForm returns the form of a ticket as it was filed, and refuses one that no longer
// has the fingerprint it was filed with.
func (t *Tx) filedForm(ctx context.Context, ticket *Ticket) (map[string]any, error) {
	var form map[string]any
	var raw []byte
	err := t.tx.QueryRow(ctx, `SELECT form FROM desk_tickets WHERE id = $1`, ticket.ID).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&form); err != nil {
		return nil, fmt.Errorf("desk: form of %s: %w", ticket.Key, err)
	}
	digest, err := FormDigest(form)
	if err != nil {
		return nil, err
	}
	if digest != ticket.FormDigest {
		return nil, fmt.Errorf("desk: the form of %s is not the one that was filed", ticket.Key)
	}
	return form, nil
}

// advance follows an approval: the other lines get their holder or their turn, and the
// ticket opens when no line is left.
func (e *Engine) advance(ctx context.Context, t *Tx, b *Bundle, ticket *Ticket, actor string) error {
	if err := e.settle(ctx, t, b, ticket, actor); err != nil {
		return err
	}
	lines, err := t.lines(ctx, ticket.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(lines, func(l ApprovalLine) bool { return l.State != ApprovalApproved }) {
		// The ticket changed all the same: who read it before is told.
		_, err := t.tx.Exec(ctx, `UPDATE desk_tickets SET version = version + 1, updated_at = now() WHERE id = $1`, ticket.ID)
		return err
	}
	open, err := t.move(ctx, ticket, TicketApproved, actor)
	if err != nil {
		return err
	}
	return e.open(ctx, t, open, actor)
}

// reject cancels the lines still waiting and rejects the ticket.
func (e *Engine) reject(ctx context.Context, t *Tx, ticket *Ticket, lines []ApprovalLine, decided, actor string) error {
	if err := t.cancelLines(ctx, lines, decided); err != nil {
		return err
	}
	_, err := t.move(ctx, ticket, TicketRejected, actor)
	return err
}

// cancelLines cancels the lines still waiting for a decision, but the one just decided.
func (t *Tx) cancelLines(ctx context.Context, lines []ApprovalLine, decided string) error {
	for _, l := range lines {
		if l.ID == decided || (l.State != ApprovalPending && l.State != ApprovalRequested) {
			continue
		}
		state, err := NextApprovalState(l.State, LineCancel)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_approvals SET state = $2, holder = NULL, blocked = false WHERE id = $1`,
			l.ID, state); err != nil {
			return err
		}
	}
	return nil
}

// move changes the state of a ticket as its machine says, with the event of it.
func (t *Tx) move(ctx context.Context, ticket *Ticket, trigger Trigger, actor string) (*Ticket, error) {
	state, err := NextTicketState(ticket.State, trigger)
	if err != nil {
		return nil, err
	}
	got, err := t.SetState(ctx, ticket.ID, ticket.Version, state, "")
	if err != nil {
		return nil, err
	}
	_, err = t.AddEvent(ctx, Event{TicketID: got.ID, Actor: actor, Kind: "ticket." + state,
		Data: map[string]any{"from": ticket.State, "state": state}})
	return got, err
}

// Reassess works out again who holds every requested line, for a set of definitions that
// just came into force: a line whose group lost its last eligible member moves to its
// fallbacks or is blocked, and a blocked one that got somebody is freed. It is what
// Loader.OnActivate is for.
func (e *Engine) Reassess(ctx context.Context, t *Tx, a Activation) error {
	rows, err := t.tx.Query(ctx, `SELECT id::text FROM desk_tickets WHERE state = $1 ORDER BY key`, StateAwaitingApproval)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) == 0 {
		return err
	}
	d, err := e.definitions(ctx, t.tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		ticket, err := t.ticket(ctx, id)
		if err != nil {
			return err
		}
		if err := e.settle(ctx, t, d.Bundle, ticket, a.Actor); err != nil {
			return err
		}
	}
	return nil
}
