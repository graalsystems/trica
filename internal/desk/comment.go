package desk

// The comments of a ticket (ADR 0074). A public one is read by whoever sees the ticket, an
// internal one by the people who work it.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
)

// Visibilities of a comment.
const (
	CommentPublic   = "public"
	CommentInternal = "internal"
)

// maxComment is the length of a comment, in characters.
const maxComment = 10000

// Comment is one comment of a ticket, as stored.
type Comment struct {
	ID          string
	Visibility  string
	Purpose     string
	AuthorActor string
	AuthorKind  string
	AuthorEmail string
	AuthorName  string
	Body        string
	CreatedAt   time.Time
}

// NewComment is what a person writes.
type NewComment struct {
	Body string
	// Visibility is public when empty.
	Visibility string
	// IdempotencyKey makes a repeated comment by the same author return the first one.
	IdempotencyKey string
}

const commentCols = `id::text, visibility, purpose, author_actor, author_kind, coalesce(author_email, ''),
	coalesce(author_name, ''), coalesce(body, ''), created_at`

func scanComment(row pgx.CollectableRow) (Comment, error) {
	var c Comment
	err := row.Scan(&c.ID, &c.Visibility, &c.Purpose, &c.AuthorActor, &c.AuthorKind, &c.AuthorEmail, &c.AuthorName,
		&c.Body, &c.CreatedAt)
	return c, err
}

// comments returns the comments of a ticket, oldest first, the internal ones only when
// asked for.
func (t *Tx) comments(ctx context.Context, ticketID string, internal bool) ([]Comment, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+commentCols+` FROM desk_comments
		WHERE ticket_id = $1 AND erased_at IS NULL AND ($2::boolean OR visibility = 'public')
		ORDER BY created_at, id`, ticketID, internal)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanComment)
}

// insider says whether somebody works a ticket, which is what reading and writing its
// internal notes takes: a desk administrator, or somebody who sees it through a group or a
// decision. The requester never is, whatever their groups.
func (t *Tx) insider(ctx context.Context, ticket *Ticket, email string, admin bool) (bool, error) {
	if admin {
		return true, nil
	}
	if actsAsRequester(ticket, email) {
		return false, nil
	}
	var in bool
	err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM desk_tickets t WHERE t.id = $2 AND (
		EXISTS (SELECT 1 FROM desk_approvals a WHERE a.ticket_id = t.id AND a.decided_by_email = $1)
		OR EXISTS (SELECT 1 FROM desk_group_members m WHERE m.kind = 'person' AND m.member = $1 AND m.group_name IN (
			SELECT a.holder FROM desk_approvals a WHERE a.ticket_id = t.id
			UNION ALL SELECT k.group_name FROM desk_tasks k WHERE k.ticket_id = t.id
			UNION ALL SELECT t.group_name
			UNION ALL SELECT w.group_name FROM desk_type_watchers w WHERE w.type_key = t.type_key))))`,
		email, ticket.ID).Scan(&in)
	return in, err
}

// AddComment writes a comment on a ticket its author sees. An internal note is written by
// the people who work the ticket only. It returns false with the first comment when the
// idempotency key was already used for the same one.
func (e *Engine) AddComment(ctx context.Context, ticketID string, n NewComment, by Viewer) (*Comment, bool, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, false, err
	}
	if n.Visibility == "" {
		n.Visibility = CommentPublic
	}
	body, err := cleanText(n.Body, maxComment, true)
	bad := &InvalidForm{}
	switch {
	case err != nil:
		bad.add("body", "%s", err)
	case body == "":
		bad.add("body", "is required")
	}
	if n.Visibility != CommentPublic && n.Visibility != CommentInternal {
		bad.add("visibility", "is public or internal")
	}
	if len([]rune(n.IdempotencyKey)) > 200 {
		bad.add("idempotency_key", "is longer than 200 characters")
	}
	if len(bad.Errors) > 0 {
		return nil, false, bad
	}
	if !uuidPattern.MatchString(ticketID) {
		return nil, false, store.ErrNotFound
	}
	actor := by.Principal.Subject

	var out *Comment
	var created bool
	err = e.Store.Write(ctx, func(t *Tx) error {
		out, created = nil, false
		ticket, err := t.seen(ctx, ticketID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		if n.Visibility == CommentInternal {
			in, err := t.insider(ctx, ticket, email, by.DeskAdmin)
			if err != nil {
				return err
			}
			if !in {
				return ErrNotAllowed
			}
		}
		if n.IdempotencyKey != "" {
			rows, err := t.tx.Query(ctx, `SELECT `+commentCols+` FROM desk_comments
				WHERE ticket_id = $1 AND author_actor = $2 AND idempotency_key = $3`, ticket.ID, actor, n.IdempotencyKey)
			if err != nil {
				return err
			}
			first, err := pgx.CollectExactlyOneRow(rows, scanComment)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return err
			case first.Body != body || first.Visibility != n.Visibility:
				return ErrIdempotencyReuse
			default:
				out = &first
				return nil
			}
		}
		out, err = t.addComment(ctx, ticket.ID, n.Visibility, body, n.IdempotencyKey, by, email)
		created = err == nil
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

// addComment stores a note, with its event, which holds its size and never its text.
func (t *Tx) addComment(ctx context.Context, ticketID, visibility, body, key string, by Viewer, email string) (*Comment, error) {
	rows, err := t.tx.Query(ctx, `INSERT INTO desk_comments (ticket_id, visibility, author_actor, author_kind, author_email,
			author_name, body, idempotency_key)
		VALUES ($1, $2, $3, 'user', $4, $5, $6, $7) RETURNING `+commentCols,
		ticketID, visibility, by.Principal.Subject, email, nullable(by.Principal.Name), body, nullable(key))
	if err != nil {
		return nil, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanComment)
	if err != nil {
		return nil, err
	}
	if _, err := t.AddEvent(ctx, Event{TicketID: ticketID, Actor: by.Principal.Subject, Kind: "comment.added",
		Data: map[string]any{"comment": c.ID, "visibility": visibility, "length": len(body)}}); err != nil {
		return nil, err
	}
	// Not a new version: a comment changes nothing a decision is taken on.
	_, err = t.tx.Exec(ctx, `UPDATE desk_tickets SET updated_at = now() WHERE id = $1`, ticketID)
	return &c, err
}
