package desk

// The storage of the desk (ADR 0074): tables of their own beside the inventory, written
// here and never by the reconcile engine.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
)

// Advisory locks of the desk. 7426201 to 7426204 belong to the rest of trica and 7426205
// is kept for the desk's background worker.
const (
	// writeLock serialises the writes of the desk, so that event identifiers follow the
	// order of the commits and a reader of the change feed skips nothing.
	writeLock int64 = 7426206
	// activationLock serialises the activations of definitions, across replicas.
	activationLock int64 = 7426207
)

var (
	// ErrStaleVersion says the ticket changed since the caller read it.
	ErrStaleVersion = errors.New("stale-version")
	// ErrIdempotencyReuse says an idempotency key was already used for another request.
	ErrIdempotencyReuse = errors.New("idempotency key already used for another request")
)

// Store reads and writes the desk's tables.
type Store struct {
	DB *store.Store
}

// Tx is a write transaction of the desk. It holds the write lock until it ends.
type Tx struct {
	tx pgx.Tx
}

// Write runs fn in a transaction that holds the write lock, committing on success. The
// lock is taken first, before any row lock, so that two writers cannot deadlock.
func (s *Store) Write(ctx context.Context, fn func(*Tx) error) error {
	return s.write(ctx, []int64{writeLock}, fn)
}

func (s *Store) write(ctx context.Context, locks []int64, fn func(*Tx) error) error {
	return s.DB.InTx(ctx, func(tx pgx.Tx) error {
		for _, l := range locks {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, l); err != nil {
				return fmt.Errorf("desk: lock: %w", err)
			}
		}
		return fn(&Tx{tx: tx})
	})
}

// Kinds of a ticket.
const (
	KindRequest  = "request"
	KindIncident = "incident"
)

// Ticket is the stored state of a ticket. What anonymisation may blank is empty once it
// has.
type Ticket struct {
	ID                 string
	Key                string
	Kind               string
	TypeKey            string
	DefinitionRevision int
	TypeDigest         string
	State              string
	HoldReason         string
	Title              string
	Form               json.RawMessage
	RequesterEmail     string
	RequesterName      string
	FiledByActor       string
	FiledByEmail       string
	FiledVia           string
	Group              string
	Version            int
	CreatedAt          time.Time
	UpdatedAt          time.Time
	// FormDigest fingerprints the form as it was filed.
	FormDigest   string
	AmountCents  *int64
	Currency     string
	RequesterSub string
	// ArrivalDate and ArrivalEntity are set for a future colleague.
	ArrivalDate   string
	ArrivalEntity string
}

// NewTicket is what a filing stores.
type NewTicket struct {
	Kind               string
	TypeKey            string
	DefinitionRevision int
	TypeDigest         string
	State              string
	Title              string
	Form               map[string]any
	AmountCents        *int64
	Currency           string
	RequesterEmail     string
	RequesterName      string
	RequesterSub       string
	FiledByActor       string
	FiledByEmail       string
	FiledVia           string
	Group              string
	FollowUpOf         string
	// IdempotencyKey makes a repeated filing by the same actor return the first ticket.
	IdempotencyKey string
	FormDigest     string
	ArrivalDate    string // YYYY-MM-DD
	ArrivalEntity  string
	// RequestDigest, when set, fingerprints the request as the caller made it, and stands
	// for the fields above when a repeated filing is told from another one.
	RequestDigest string
}

// requestDigest fingerprints what the caller asked for: not the definitions in force nor
// what the server derived from them, which may differ between a request and its retry.
func (n *NewTicket) requestDigest() (string, error) {
	if n.RequestDigest != "" {
		return n.RequestDigest, nil
	}
	raw, err := json.Marshal([]any{n.TypeKey, n.Title, n.Form, strings.ToLower(n.RequesterEmail), n.RequesterName, n.FollowUpOf})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

const ticketCols = `id::text, key, kind, type_key, definition_revision, type_digest, state,
	coalesce(hold_reason, ''), coalesce(title, ''), form, coalesce(requester_email, ''),
	coalesce(requester_name, ''), filed_by_actor, coalesce(filed_by_email, ''), filed_via,
	coalesce(group_name, ''), version, created_at, updated_at, coalesce(form_digest, ''), amount_cents,
	coalesce(currency, ''), coalesce(requester_sub, ''), coalesce(arrival_date::text, ''),
	coalesce(arrival_entity, '')`

func scanTicket(row pgx.Row) (*Ticket, error) {
	var t Ticket
	err := row.Scan(&t.ID, &t.Key, &t.Kind, &t.TypeKey, &t.DefinitionRevision, &t.TypeDigest, &t.State,
		&t.HoldReason, &t.Title, &t.Form, &t.RequesterEmail, &t.RequesterName, &t.FiledByActor,
		&t.FiledByEmail, &t.FiledVia, &t.Group, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.FormDigest,
		&t.AmountCents, &t.Currency, &t.RequesterSub, &t.ArrivalDate, &t.ArrivalEntity)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Ticket returns one ticket by id. It does not check who asks.
func (s *Store) Ticket(ctx context.Context, id string) (*Ticket, error) {
	return scanTicket(s.DB.Pool.QueryRow(ctx, `SELECT `+ticketCols+` FROM desk_tickets WHERE id = $1`, id))
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// repeated returns the ticket an actor already filed under an idempotency key for the
// request of this fingerprint, nil when the key was never used, and ErrIdempotencyReuse
// when it was used for another request.
func (t *Tx) repeated(ctx context.Context, actor, key, digest string) (*Ticket, error) {
	var id, first string
	err := t.tx.QueryRow(ctx, `SELECT id::text, coalesce(idempotency_digest, '') FROM desk_tickets
		WHERE filed_by_actor = $1 AND idempotency_key = $2`, actor, key).Scan(&id, &first)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case first != digest:
		return nil, ErrIdempotencyReuse
	}
	return t.ticket(ctx, id)
}

func (t *Tx) ticket(ctx context.Context, id string) (*Ticket, error) {
	return scanTicket(t.tx.QueryRow(ctx, `SELECT `+ticketCols+` FROM desk_tickets WHERE id = $1`, id))
}

// CreateTicket stores a ticket and gives it its key. With an idempotency key already used
// by the same actor for the same request, it returns the ticket of that first request and
// false.
func (t *Tx) CreateTicket(ctx context.Context, n NewTicket) (*Ticket, bool, error) {
	digest, err := n.requestDigest()
	if err != nil {
		return nil, false, fmt.Errorf("desk: form: %w", err)
	}
	if n.IdempotencyKey != "" {
		got, err := t.repeated(ctx, n.FiledByActor, n.IdempotencyKey, digest)
		if got != nil || err != nil {
			return got, false, err
		}
	}
	prefix := "REQ"
	if n.Kind == KindIncident {
		prefix = "INC"
	}
	var seq int64
	if err := t.tx.QueryRow(ctx, `SELECT nextval('desk_ticket_key_seq')`).Scan(&seq); err != nil {
		return nil, false, err
	}
	form, err := json.Marshal(n.Form)
	if err != nil {
		return nil, false, fmt.Errorf("desk: form: %w", err)
	}
	got, err := scanTicket(t.tx.QueryRow(ctx, `
		INSERT INTO desk_tickets (key, kind, type_key, definition_revision, type_digest, state, title, form,
			amount_cents, currency, requester_email, requester_name, requester_sub, filed_by_actor,
			filed_by_email, filed_via, group_name, follow_up_of, idempotency_key, idempotency_digest,
			form_digest, arrival_date, arrival_entity)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
			$21, $22::text::date, $23)
		RETURNING `+ticketCols,
		fmt.Sprintf("%s-%06d", prefix, seq), n.Kind, n.TypeKey, n.DefinitionRevision, n.TypeDigest, n.State,
		nullable(n.Title), form, n.AmountCents, nullable(n.Currency), nullable(strings.ToLower(n.RequesterEmail)),
		nullable(n.RequesterName), nullable(n.RequesterSub), n.FiledByActor,
		nullable(strings.ToLower(n.FiledByEmail)), n.FiledVia, nullable(n.Group), nullable(n.FollowUpOf),
		nullable(n.IdempotencyKey), digest, nullable(n.FormDigest), nullable(n.ArrivalDate), nullable(n.ArrivalEntity)))
	if err != nil {
		return nil, false, fmt.Errorf("desk: new ticket: %w", err)
	}
	return got, true, nil
}

// SetState moves a ticket to another state if it is still at the version the caller read,
// and returns ErrStaleVersion otherwise. holdReason goes with "on_hold" only. It does not
// say whether the move is allowed: that is the engine's.
func (t *Tx) SetState(ctx context.Context, id string, version int, state, holdReason string) (*Ticket, error) {
	got, err := scanTicket(t.tx.QueryRow(ctx, `
		UPDATE desk_tickets SET state = $3, hold_reason = $4, version = version + 1, updated_at = now(),
			resolved_at = CASE WHEN $3 = 'resolved' THEN now() WHEN $3 = 'closed' THEN resolved_at END,
			closed_at = CASE WHEN $3 IN ('closed', 'rejected', 'cancelled') THEN now() END
		WHERE id = $1 AND version = $2
		RETURNING `+ticketCols, id, version, state, nullable(holdReason)))
	if !errors.Is(err, store.ErrNotFound) {
		return got, err
	}
	var exists bool
	if err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM desk_tickets WHERE id = $1)`, id).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrStaleVersion
	}
	return nil, store.ErrNotFound
}

// Event is one line of the history of a ticket. Data holds identifiers, states, counts
// and sizes: an event is never erased, so it may not hold what a person wrote.
type Event struct {
	TicketID string
	Actor    string
	Kind     string
	Data     map[string]any
}

// identifier is what a string of an event may look like: no space and no "@", so that
// neither a sentence nor an address gets in.
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

func checkEventValue(v any) bool {
	switch v := v.(type) {
	case nil, bool, int, int32, int64:
		return true
	case string:
		return identifier.MatchString(v)
	case []string:
		for _, s := range v {
			if !identifier.MatchString(s) {
				return false
			}
		}
		return true
	}
	return false
}

// AddEvent appends an event and returns its identifier. The write lock of the
// transaction makes identifiers grow in the order of the commits.
func (t *Tx) AddEvent(ctx context.Context, e Event) (int64, error) {
	data := map[string]any{}
	for k, v := range e.Data {
		if !identifier.MatchString(k) || !checkEventValue(v) {
			return 0, fmt.Errorf("desk: event %s: %q is not an identifier, a state, a count or a size", e.Kind, k)
		}
		data[k] = v
	}
	var id int64
	err := t.tx.QueryRow(ctx, `INSERT INTO desk_events (ticket_id, actor, kind, data) VALUES ($1, $2, $3, $4) RETURNING id`,
		e.TicketID, e.Actor, e.Kind, data).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("desk: event %s: %w", e.Kind, err)
	}
	return id, t.announce(ctx, e, id)
}
