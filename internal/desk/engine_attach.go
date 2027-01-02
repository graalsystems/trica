package desk

// The engine side of attachments (ADR 0088): uploading, referencing at filing and on a
// ticket, downloading, and the purge of what nobody referenced. Everything that leaves this
// file names attachments by identifier, size and digest, never by name or content.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

// uploadLock is the advisory lock namespace of the per-person upload lock, taken around the
// quota sum and the insert so that two uploads of one person cannot both fit the last bytes.
const uploadLock int64 = 7426208

// Attachment is the record of a file, without its bytes.
type Attachment struct {
	ID string
	// TicketID and AttachedAt are empty while the upload is pending.
	TicketID string
	// Field is the file field it answers, empty when it was added to the ticket.
	Field     string
	Name      string
	MediaType string
	Size      int
	// SHA256 is that of the bytes, in hexadecimal.
	SHA256         string
	CreatedByEmail string
	CreatedByName  string
	CreatedAt      time.Time
	AttachedAt     *time.Time
}

const attachmentCols = `id::text, coalesce(ticket_id::text, ''), coalesce(field_key, ''), name, media_type, size, sha256,
	created_by_email, coalesce(created_by_name, ''), created_at, attached_at`

func scanAttachment(row pgx.Row) (Attachment, error) {
	var a Attachment
	err := row.Scan(&a.ID, &a.TicketID, &a.Field, &a.Name, &a.MediaType, &a.Size, &a.SHA256, &a.CreatedByEmail,
		&a.CreatedByName, &a.CreatedAt, &a.AttachedAt)
	return a, err
}

func (e *Engine) quota() int64 {
	if e.AttachmentQuota > 0 {
		return e.AttachmentQuota
	}
	return DefaultDailyQuota
}

// Upload keeps a file as a pending upload owned by the caller, who must be a person. What
// the file is is decided here, from its content.
func (e *Engine) Upload(ctx context.Context, p *auth.Principal, name string, content []byte) (*Attachment, error) {
	email, err := e.Store.identify(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(content) > MaxAttachmentBytes {
		return nil, ErrAttachmentTooLarge
	}
	kind, err := SniffType(content)
	if err != nil {
		return nil, err
	}
	clean, ok := CleanAttachmentName(name)
	if !ok {
		bad := &InvalidForm{}
		bad.add("name", "is required, at most %d characters", MaxAttachmentName)
		return nil, bad
	}
	var out Attachment
	err = e.Store.DB.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, uploadLock, email); err != nil {
			return fmt.Errorf("desk: lock: %w", err)
		}
		var used int64
		var wait *float64
		if err := tx.QueryRow(ctx, `SELECT coalesce(sum(size), 0)::bigint,
				extract(epoch FROM min(created_at) + make_interval(secs => $2) - now())::float8
			FROM desk_attachments WHERE created_by_email = $1 AND created_at > now() - make_interval(secs => $2)`,
			email, PendingLifetime.Seconds()).Scan(&used, &wait); err != nil {
			return err
		}
		if used+int64(len(content)) > e.quota() {
			after := time.Second
			if wait != nil {
				after = max(after, time.Duration(math.Ceil(*wait))*time.Second)
			}
			return &QuotaError{RetryAfter: after}
		}
		var err error
		out, err = scanAttachment(tx.QueryRow(ctx, `INSERT INTO desk_attachments (name, media_type, size, sha256, content,
				created_by_actor, created_by_email, created_by_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+attachmentCols,
			clean, kind, len(content), SumBytes(content), content, p.Subject, email, nullable(p.Name)))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// errUnknownUpload says an identifier is not a pending upload of the caller: there is no such
// upload, it is somebody else's, or it was used. The three are not told apart.
var errUnknownUpload = errors.New("unknown upload")

// claim is a pending upload a field is answered with; an empty field is an upload added to a
// ticket.
type claim struct{ field, id string }

// attach makes pending uploads of a person the attachments of a ticket, in the transaction
// that holds the write lock. It refuses, and changes nothing, when one is not theirs or
// pending, or when the ticket would hold more than MaxTicketAttachmentBytes.
func (t *Tx) attach(ctx context.Context, ticket *Ticket, email, actor string, claims []claim) ([]Attachment, error) {
	if len(claims) == 0 {
		return nil, nil
	}
	ids := make([]string, len(claims))
	for i, c := range claims {
		ids[i] = c.id
	}
	if len(ids) != len(slices.Compact(slices.Sorted(slices.Values(ids)))) {
		return nil, errUnknownUpload
	}
	rows, err := t.tx.Query(ctx, `SELECT `+attachmentCols+` FROM desk_attachments
		WHERE id = ANY($1::text[]::uuid[]) AND created_by_email = $2 AND ticket_id IS NULL ORDER BY id FOR UPDATE`, ids, email)
	if err != nil {
		return nil, err
	}
	pending, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attachment, error) { return scanAttachment(r) })
	if err != nil {
		return nil, err
	}
	if len(pending) != len(ids) {
		return nil, errUnknownUpload
	}
	var total int64
	if err := t.tx.QueryRow(ctx, `SELECT coalesce(sum(size), 0)::bigint FROM desk_attachments WHERE ticket_id = $1`, ticket.ID).Scan(&total); err != nil {
		return nil, err
	}
	for _, a := range pending {
		total += int64(a.Size)
	}
	if total > MaxTicketAttachmentBytes {
		return nil, ErrAttachmentTicketFull
	}
	out := make([]Attachment, 0, len(claims))
	for _, c := range claims {
		a, err := scanAttachment(t.tx.QueryRow(ctx, `UPDATE desk_attachments SET ticket_id = $2, field_key = $3,
			attached_at = clock_timestamp() WHERE id = $1 RETURNING `+attachmentCols, c.id, ticket.ID, nullable(c.field)))
		if err != nil {
			return nil, err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: ticket.ID, Actor: actor, Kind: "attachment.added",
			Data: map[string]any{"attachment": a.ID, "size": a.Size, "sha256": "sha256:" + a.SHA256}}); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// attachAtFiling attaches the uploads the answers of a new ticket name. An upload that is not
// the filer's, or not pending, is refused as the field's own mistake, whichever it is.
func (t *Tx) attachAtFiling(ctx context.Context, ticket *Ticket, email, actor string, files map[string][]string) error {
	var claims []claim
	for _, k := range slices.Sorted(maps.Keys(files)) {
		for _, id := range files[k] {
			claims = append(claims, claim{field: k, id: id})
		}
	}
	_, err := t.attach(ctx, ticket, email, actor, claims)
	if errors.Is(err, errUnknownUpload) {
		bad := &InvalidForm{}
		for _, k := range slices.Sorted(maps.Keys(files)) {
			bad.add(k, "names an upload that is not yours or was used")
		}
		return bad
	}
	if errors.Is(err, ErrAttachmentTicketFull) {
		bad := &InvalidForm{}
		for _, k := range slices.Sorted(maps.Keys(files)) {
			bad.add(k, "the files of a ticket hold at most %d MiB together", MaxTicketAttachmentBytes>>20)
		}
		return bad
	}
	return err
}

// AddAttachments attaches pending uploads of the caller to a ticket they see, as whoever may
// comment on it does. A ticket that is over takes none.
func (e *Engine) AddAttachments(ctx context.Context, ticketID string, uploads []string, by Viewer) ([]Attachment, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(ticketID) {
		return nil, store.ErrNotFound
	}
	claims := make([]claim, len(uploads))
	bad := &InvalidForm{}
	if len(uploads) == 0 || len(uploads) > 20 {
		bad.add("uploads", "names between 1 and 20 uploads")
	}
	for i, id := range uploads {
		if !uuidPattern.MatchString(id) {
			bad.add("uploads", "wants the identifiers of uploads")
			break
		}
		claims[i] = claim{id: id}
	}
	var out []Attachment
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		ticket, err := t.seen(ctx, ticketID, email, by.DeskAdmin)
		if err != nil {
			return err // not found for whoever may not see it, before anything else is said
		}
		if len(bad.Errors) > 0 {
			return bad
		}
		if _, err := t.tx.Exec(ctx, `SELECT 1 FROM desk_tickets WHERE id = $1 FOR UPDATE`, ticket.ID); err != nil {
			return err
		}
		// Read under the lock: the state that counts is the one the attachment lands in.
		if ticket, err = t.ticket(ctx, ticket.ID); err != nil {
			return err
		}
		if attachmentsClosed(ticket.State) {
			return ErrAttachmentClosed
		}
		out, err = t.attach(ctx, ticket, email, by.Principal.Subject, claims)
		if errors.Is(err, errUnknownUpload) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		// A decision taken on what was read before must fail, as it does after any change.
		return t.touch(ctx, ticket.ID)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// attachmentsClosed says a ticket in this state takes no new attachment.
func attachmentsClosed(state string) bool {
	return slices.Contains([]string{StateResolved, StateClosed, StateRejected, StateCancelled}, state)
}

// Download returns an attachment with its bytes to somebody who sees its ticket. For anybody
// else, and for an identifier that is nothing, the error is store.ErrNotFound.
func (e *Engine) Download(ctx context.Context, ticketID, id string, by Viewer) (*Attachment, []byte, error) {
	ticket, err := e.Store.TicketFor(ctx, ticketID, by)
	if err != nil {
		return nil, nil, err
	}
	if !uuidPattern.MatchString(id) {
		return nil, nil, store.ErrNotFound
	}
	var content []byte
	var a Attachment
	err = e.Store.DB.Pool.QueryRow(ctx, `SELECT `+attachmentCols+`, content FROM desk_attachments
		WHERE id = $1 AND ticket_id = $2`, id, ticket.ID).
		Scan(&a.ID, &a.TicketID, &a.Field, &a.Name, &a.MediaType, &a.Size, &a.SHA256, &a.CreatedByEmail,
			&a.CreatedByName, &a.CreatedAt, &a.AttachedAt, &content)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, store.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return &a, content, nil
}

// attachments returns the attachments of a ticket, in the order they were attached.
func (t *Tx) attachments(ctx context.Context, ticketID string) ([]Attachment, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+attachmentCols+` FROM desk_attachments WHERE ticket_id = $1
		ORDER BY attached_at, id`, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attachment, error) { return scanAttachment(r) })
}

// decisionDigest is what a decision taken now on a ticket would keep: the digest of the form
// and of the attachments, as they are in this transaction.
func (t *Tx) decisionDigest(ctx context.Context, ticket *Ticket) (string, error) {
	list, err := t.attachments(ctx, ticket.ID)
	if err != nil {
		return "", err
	}
	return DecisionDigest(ticket.FormDigest, refsOf(list)), nil
}

func refsOf(list []Attachment) []AttachmentRef {
	refs := make([]AttachmentRef, len(list))
	for i, a := range list {
		refs[i] = AttachmentRef{Field: a.Field, SHA256: a.SHA256}
	}
	return refs
}

// purgeUploads removes the uploads nobody referenced in PendingLifetime: the only deletion
// of the desk, of rows that were never part of a ticket. Its failure is the caller's to join,
// it does not keep the other timers from running.
func (e *Engine) purgeUploads(ctx context.Context) error {
	rows, err := e.Store.DB.Pool.Query(ctx, `DELETE FROM desk_attachments WHERE ticket_id IS NULL
		AND created_at < now() - make_interval(secs => $1) RETURNING id::text`, PendingLifetime.Seconds())
	if err != nil {
		return fmt.Errorf("desk: timers: purge: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("desk: timers: purge: %w", err)
	}
	if len(ids) > 0 {
		log := e.Log
		if log == nil {
			log = slog.Default()
		}
		log.Info("attachment.purged", "source", "desk", "count", len(ids), "attachment_ids", ids)
	}
	return nil
}
