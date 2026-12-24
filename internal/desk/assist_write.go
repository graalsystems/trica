package desk

// What the desk's MCP endpoint writes, besides filing: an internal note, by a person who
// works the ticket or by a software agent (ADR 0083).

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
)

// What a note is for.
const (
	PurposeNote             = "note"
	PurposeDecisionBrief    = "decision_brief"
	PurposeHandoffDraft     = "handoff_draft"
	PurposePublicReplyDraft = "public_reply_draft"
	PurposeAgentStatus      = "agent_status"
)

var purposes = []string{PurposeNote, PurposeDecisionBrief, PurposeHandoffDraft, PurposePublicReplyDraft, PurposeAgentStatus}

// NewNote is an internal note.
type NewNote struct {
	Body    string
	Purpose string // note when empty
	// ExpectedVersion is the version of the ticket the author read.
	ExpectedVersion int
	// ActionKey makes a repeat by the same author return the first note.
	ActionKey string
	// WorkItem, when set, names the work item the note is written for; the event keeps it.
	WorkItem string
}

// Note writes an internal note on a ticket the caller works. It returns false with the
// first note when the action key was already used for the same one, and ErrStaleVersion
// when the ticket is no longer in the version the author read.
func (e *Engine) Note(ctx context.Context, ref string, n NewNote, by Viewer) (*Comment, bool, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return nil, false, err
	}
	if c.member == "" {
		return nil, false, ErrIdentityConflict
	}
	if n.Purpose == "" {
		n.Purpose = PurposeNote
	}
	body, err := cleanText(n.Body, maxComment, true)
	bad := &InvalidForm{}
	switch {
	case err != nil:
		bad.add("body", "%s", err)
	case body == "":
		bad.add("body", "is required")
	}
	if !slices.Contains(purposes, n.Purpose) {
		bad.add("purpose", "is note, decision_brief, handoff_draft, public_reply_draft or agent_status")
	}
	if n.ActionKey == "" || len([]rune(n.ActionKey)) > 200 {
		bad.add("action_key", "is required, at most 200 characters")
	}
	if n.WorkItem != "" && !identifier.MatchString(n.WorkItem) {
		bad.add("work_item_key", "is not an identifier")
	}
	if len(bad.Errors) > 0 {
		return nil, false, bad
	}
	id, err := e.Store.TicketID(ctx, ref)
	if err != nil {
		return nil, false, err
	}
	actor := by.Principal.Subject
	kind, email := string(auth.KindUser), c.member
	if c.kind == memberSource {
		kind, email = string(auth.KindToken), ""
	}

	var out *Comment
	var created bool
	err = e.Store.Write(ctx, func(t *Tx) error {
		out, created = nil, false
		d, err := e.definitions(ctx, t.tx)
		if err != nil {
			return err
		}
		ticket, err := visible(ctx, t.tx, d, c, id)
		if err != nil {
			return err
		}
		if c.kind == memberPerson {
			in, err := t.insider(ctx, ticket, email, by.DeskAdmin)
			if err != nil {
				return err
			}
			if !in {
				return ErrNotAllowed
			}
		}
		// Before the version: a repeat of a note that was written is that note, whatever
		// happened to the ticket since.
		rows, err := t.tx.Query(ctx, `SELECT `+commentCols+` FROM desk_comments
			WHERE ticket_id = $1 AND author_actor = $2 AND idempotency_key = $3`, ticket.ID, actor, n.ActionKey)
		if err != nil {
			return err
		}
		first, err := pgx.CollectExactlyOneRow(rows, scanComment)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		case first.Body != body || first.Visibility != CommentInternal || first.Purpose != n.Purpose:
			return ErrIdempotencyReuse
		default:
			out = &first
			return nil
		}
		if ticket.Version != n.ExpectedVersion {
			return ErrStaleVersion
		}
		rows, err = t.tx.Query(ctx, `INSERT INTO desk_comments (ticket_id, visibility, purpose, author_actor, author_kind,
				author_email, author_name, body, idempotency_key)
			VALUES ($1, 'internal', $2, $3, $4, $5, $6, $7, $8) RETURNING `+commentCols,
			ticket.ID, n.Purpose, actor, kind, nullable(email), nullable(by.Principal.Name), body, n.ActionKey)
		if err != nil {
			return err
		}
		got, err := pgx.CollectExactlyOneRow(rows, scanComment)
		if err != nil {
			return err
		}
		data := map[string]any{"comment": got.ID, "visibility": CommentInternal, "purpose": n.Purpose, "length": len(body)}
		if n.WorkItem != "" {
			data["work_item"] = n.WorkItem
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "comment.added", Data: data}); err != nil {
			return err
		}
		// Not a new version: a note changes nothing a decision is taken on.
		if _, err := t.tx.Exec(ctx, `UPDATE desk_tickets SET updated_at = now() WHERE id = $1`, ticket.ID); err != nil {
			return err
		}
		out, created = &got, true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

// Plan is Preview with, for each line in the order of the preview, the addresses of those
// who may decide it: whoever files is told who will be asked.
func (e *Engine) Plan(ctx context.Context, s Submission, p *auth.Principal) (*Preview, [][]string, error) {
	got, err := e.Preview(ctx, s, p)
	if err != nil {
		return nil, nil, err
	}
	d, err := e.definitions(ctx, e.Store.DB.Pool)
	if err != nil {
		return nil, nil, err
	}
	filer, err := person(p)
	if err != nil {
		return nil, nil, err
	}
	excluded := map[string]bool{got.RequesterEmail: true, filer: true}
	out := make([][]string, len(got.Approvals))
	for i := range got.Approvals {
		_, out[i] = d.Bundle.holder(got.Approvals[i].chain(), excluded)
	}
	return got, out, nil
}
