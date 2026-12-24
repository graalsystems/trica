package desk

// Which account an address belongs to (ADR 0074). Groups, tickets and approvals name
// people by their address, and an address can be given to somebody else: the first subject
// that presents one holds it. Another subject presenting it has no right the address gives
// until a desk administrator confirms it.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

// ErrIdentityConflict says the caller's address is held by another account.
var ErrIdentityConflict = errors.New("identity-conflict")

// seenEvery is how often the last use of a binding is written down.
const seenEvery = 24 * time.Hour

// bind records that a subject presented an address, and says whether another subject holds
// it. It opens its own transactions: it is not called inside a write.
func (s *Store) bind(ctx context.Context, subject, email, name string) (conflicted bool, err error) {
	var stale bool
	err = s.DB.Pool.QueryRow(ctx, `SELECT conflict_with IS NOT NULL, last_seen < now() - make_interval(secs => $3)
		FROM desk_identities WHERE sub = $1 AND email = $2`, subject, email, seenEvery.Seconds()).Scan(&conflicted, &stale)
	switch {
	case err == nil:
		if stale {
			_, err = s.DB.Pool.Exec(ctx, `UPDATE desk_identities SET last_seen = now(), display_name = $3
				WHERE sub = $1 AND email = $2`, subject, email, nullable(name))
		}
		return conflicted, err
	case !errors.Is(err, pgx.ErrNoRows):
		return false, err
	}
	// The write lock makes one first use of an address come before the other.
	err = s.Write(ctx, func(t *Tx) error {
		return t.tx.QueryRow(ctx, `INSERT INTO desk_identities (sub, email, display_name, conflict_with)
			VALUES ($1, $2, $3, (SELECT sub FROM desk_identities WHERE email = $2 AND conflict_with IS NULL))
			ON CONFLICT (sub, email) DO UPDATE SET last_seen = now()
			RETURNING conflict_with IS NOT NULL`, subject, email, nullable(name)).Scan(&conflicted)
	})
	return conflicted, err
}

// identify is the address of a person who may act under it.
func (s *Store) identify(ctx context.Context, p *auth.Principal) (string, error) {
	email, err := person(p)
	if err != nil {
		return "", err
	}
	conflicted, err := s.bind(ctx, p.Subject, email, p.Name)
	if err != nil {
		return "", err
	}
	if conflicted {
		return "", ErrIdentityConflict
	}
	return email, nil
}

// reader is who reads: their subject, and their address when it is theirs. Without it they
// read what they filed under their subject, and no more.
func (s *Store) reader(ctx context.Context, p *auth.Principal) (email, subject string, err error) {
	email, err = s.identify(ctx, p)
	switch {
	case errors.Is(err, ErrIdentityConflict):
		return "", p.Subject, nil
	case err != nil:
		return "", "", err
	}
	return email, p.Subject, nil
}

// Identity is one address a subject presented.
type Identity struct {
	Subject   string
	Email     string
	Name      string
	FirstSeen time.Time
	LastSeen  time.Time
	// HeldBy is the subject that holds the address instead; "" when this one does.
	HeldBy string
}

const identityCols = `sub, email, coalesce(display_name, ''), first_seen, last_seen, coalesce(conflict_with, '')`

// maxConflicts bounds the list of conflicts.
const maxConflicts = 200

// Conflicts returns the bindings that wait for a confirmation, or were set aside by one,
// newest first. It does not check who asks.
func (s *Store) Conflicts(ctx context.Context) ([]Identity, error) {
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+identityCols+` FROM desk_identities WHERE conflict_with IS NOT NULL
		ORDER BY first_seen DESC, sub, email LIMIT $1`, maxConflicts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Identity])
}

// ConfirmIdentity gives an address to a subject it is in conflict for: a signed-in desk
// administrator, for somebody else than themself. The subject that held it loses it.
func (e *Engine) ConfirmIdentity(ctx context.Context, subject, email string, by Viewer) error {
	if by.Principal == nil || !by.Principal.Interactive {
		return ErrHumanOnly
	}
	if !by.DeskAdmin {
		return ErrNotAllowed
	}
	if _, err := e.Store.identify(ctx, by.Principal); err != nil {
		return err
	}
	if subject == by.Principal.Subject {
		return ErrNotEligible
	}
	return e.Store.Write(ctx, func(t *Tx) error {
		var conflicted bool
		err := t.tx.QueryRow(ctx, `SELECT conflict_with IS NOT NULL FROM desk_identities WHERE sub = $1 AND email = lower($2)`,
			subject, email).Scan(&conflicted)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return store.ErrNotFound
		case err != nil:
			return err
		case !conflicted:
			return nil // confirmed already
		}
		// The holder first: an address has one.
		if _, err := t.tx.Exec(ctx, `UPDATE desk_identities SET conflict_with = $1, confirmed_by = NULL
			WHERE email = lower($2) AND sub <> $1`, subject, email); err != nil {
			return err
		}
		_, err = t.tx.Exec(ctx, `UPDATE desk_identities SET conflict_with = NULL, confirmed_by = $3
			WHERE sub = $1 AND email = lower($2)`, subject, email, by.Principal.Subject)
		return err
	})
}
