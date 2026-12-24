package desk

// Activation of the definitions (ADR 0074): a server reads its definitions directory when
// it starts, or when a person asks it to, and never on its own. The set in force is in the
// database, so that every replica serves the same one.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/store"
)

// Reasons for which definitions are refused.
const (
	// RefusedInvalid: the directory cannot be read or does not pass the validator.
	RefusedInvalid = "invalid"
	// RefusedStale: its revision is lower than the one in force.
	RefusedStale = "stale"
	// RefusedConflict: it has the revision in force and another content.
	RefusedConflict = "conflict"
)

// Refusal is the error of definitions that change nothing.
type Refusal struct {
	Reason string
	Err    error
}

func (r *Refusal) Error() string {
	return "desk: definitions refused (" + r.Reason + "): " + r.Err.Error()
}

// Unwrap returns what was found wrong.
func (r *Refusal) Unwrap() error { return r.Err }

// Definitions is a set of definitions that was activated.
type Definitions struct {
	Revision    int
	Digest      string
	Bundle      *Bundle
	ActivatedAt time.Time
}

// Members is who a group holds.
type Members struct {
	People  []string // e-mail addresses, lower case, sorted
	Sources []string // machine sources, sorted
}

// GroupChange is a group whose members differ from the previous set. A group that is new
// or gone has an empty side.
type GroupChange struct {
	Name          string
	Before, After Members
}

// Activation is what a set of definitions changed when it came into force.
type Activation struct {
	Actor            string
	Revision         int
	PreviousRevision int // 0: there was none
	Digest           string
	Groups           []GroupChange // by name
}

// Auditor is the audit log, as the loader uses it: it appends inside the transaction of the
// activation, so that one is never without the other and no second connection is needed.
type Auditor interface {
	AppendTx(ctx context.Context, tx pgx.Tx, e audit.Entry) (*audit.Entry, error)
}

// Loader activates the definitions of a directory.
type Loader struct {
	Store *Store
	Dir   string
	Audit Auditor
	Log   *slog.Logger
	// OnActivate, when set, runs inside the transaction that activates: what it writes
	// (messages to the people concerned) commits with the activation, and its error
	// cancels it.
	OnActivate func(ctx context.Context, tx *Tx, a Activation) error
}

// Load reads the directory and puts it in force if its revision is strictly higher than
// the one in force; actor is who asked, as the audit log records it. It returns nil when
// the directory holds what is already in force, and a *Refusal when the directory changes
// nothing because it is wrong or old. Another error is a failure to be tried again.
func (l *Loader) Load(ctx context.Context, actor string) (*Activation, error) {
	sources, b, digest, err := read(l.Dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for name, data := range sources {
		files[name] = string(data)
	}
	content, err := json.Marshal(storedContent{Files: files})
	if err != nil {
		return nil, err
	}

	var done *Activation
	err = l.Store.write(ctx, []int64{activationLock, writeLock}, func(t *Tx) error {
		done = nil
		var current int
		var currentDigest string
		err := t.tx.QueryRow(ctx, `SELECT revision, digest FROM desk_definitions ORDER BY revision DESC LIMIT 1`).
			Scan(&current, &currentDigest)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		case b.Revision <= current:
			// The same as in force changes nothing.
			return Supersedes(b.Revision, digest, current, currentDigest)
		}

		before, err := t.groups(ctx)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `INSERT INTO desk_definitions (revision, digest, content) VALUES ($1, $2, $3)`,
			b.Revision, digest, content); err != nil {
			return err
		}
		if err := t.replaceGroups(ctx, b); err != nil {
			return err
		}
		a := Activation{Actor: actor, Revision: b.Revision, PreviousRevision: current, Digest: digest}
		after, err := t.groups(ctx)
		if err != nil {
			return err
		}
		a.Groups = changedGroups(before, after)
		if l.OnActivate != nil {
			if err := l.OnActivate(ctx, t, a); err != nil {
				return err
			}
		}
		// Last, and before the commit: who may approve does not change without its
		// entry. The names of the groups only, never their members.
		names := []string{}
		for _, g := range a.Groups {
			names = append(names, g.Name)
		}
		if _, err := l.Audit.AppendTx(ctx, t.tx, audit.Entry{
			Actor: actor, Action: "desk.definitions.activate", Target: "desk/definitions/" + strconv.Itoa(a.Revision),
			Details: map[string]any{"revision": a.Revision, "previous_revision": current, "digest": digest, "groups_changed": names},
		}); err != nil {
			return err
		}
		done = &a
		return nil
	})
	if err != nil {
		return nil, err
	}
	if done != nil && l.Log != nil {
		l.Log.Info("desk definitions activated", "revision", done.Revision, "previous_revision", done.PreviousRevision,
			"digest", done.Digest, "groups_changed", len(done.Groups))
	}
	return done, nil
}

// read parses and validates the directory.
func read(dir string) (map[string][]byte, *Bundle, string, error) {
	sources, err := ReadSources(dir)
	if err != nil {
		return nil, nil, "", &Refusal{RefusedInvalid, err}
	}
	b, _, err := FromSources(sources)
	if err != nil {
		return nil, nil, "", &Refusal{RefusedInvalid, err}
	}
	if err := b.Validate(); err != nil {
		return nil, nil, "", &Refusal{RefusedInvalid, err}
	}
	digest, err := b.Fingerprint()
	return sources, b, digest, err
}

// Inspect reads a definitions directory and returns its revision and fingerprint, or why
// it cannot be activated. It changes nothing.
func Inspect(dir string) (revision int, digest string, err error) {
	_, b, digest, err := read(dir)
	if err != nil {
		return 0, "", err
	}
	return b.Revision, digest, nil
}

// Supersedes returns a *Refusal when a set of definitions may not replace the one in
// force: a lower revision, or another content under the same one.
func Supersedes(revision int, digest string, current int, currentDigest string) error {
	switch {
	case revision < current:
		return &Refusal{RefusedStale, fmt.Errorf("revision %d is lower than revision %d in force", revision, current)}
	case revision == current && digest != currentDigest:
		return &Refusal{RefusedConflict, fmt.Errorf("the content changed without raising the revision above %d", current)}
	}
	return nil
}

type storedContent struct {
	Files map[string]string `json:"files"`
}

// bundle parses the files a set of definitions was stored with.
func (c storedContent) bundle() (*Bundle, error) {
	sources := map[string][]byte{}
	for name, text := range c.Files {
		sources[name] = []byte(text)
	}
	b, _, err := FromSources(sources)
	return b, err
}

// Active returns the definitions in force, store.ErrNotFound when none ever were. It
// parses what was validated at activation and does not validate it again, so that a
// release with stricter rules keeps serving its tickets.
func (s *Store) Active(ctx context.Context) (*Definitions, error) {
	var d Definitions
	var content storedContent
	err := s.DB.Pool.QueryRow(ctx, `SELECT revision, digest, content, activated_at FROM desk_definitions
		ORDER BY revision DESC LIMIT 1`).Scan(&d.Revision, &d.Digest, &content, &d.ActivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if d.Bundle, err = content.bundle(); err != nil {
		return nil, fmt.Errorf("desk: definitions of revision %d, in force: %w", d.Revision, err)
	}
	return &d, nil
}

// Revision returns the definitions of one revision, the one in force or an earlier one:
// those a ticket was filed under. store.ErrNotFound when it was never activated.
func (s *Store) Revision(ctx context.Context, revision int) (*Definitions, error) {
	return readDefinitions(ctx, s.DB.Pool, revision)
}

func readDefinitions(ctx context.Context, q querier, revision int) (*Definitions, error) {
	d := Definitions{Revision: revision}
	var content storedContent
	err := q.QueryRow(ctx, `SELECT digest, content, activated_at FROM desk_definitions WHERE revision = $1`, revision).
		Scan(&d.Digest, &content, &d.ActivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if d.Bundle, err = content.bundle(); err != nil {
		return nil, fmt.Errorf("desk: definitions of revision %d: %w", revision, err)
	}
	return &d, nil
}

// Fingerprint is the fingerprint of a whole set of definitions: its revision and the
// fingerprint of every entry, so that comments and the order of keys do not count.
func (b *Bundle) Fingerprint() (string, error) {
	raw, err := json.Marshal(b.Lock()) // map keys come out sorted
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// groups returns the groups of the set in force, by name.
func (t *Tx) groups(ctx context.Context) (map[string]Members, error) {
	rows, err := t.tx.Query(ctx, `SELECT g.name, coalesce(m.kind, ''), coalesce(m.member, '')
		FROM desk_groups g LEFT JOIN desk_group_members m ON m.group_name = g.name
		ORDER BY g.name, m.kind, m.member COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	out := map[string]Members{}
	var name, kind, member string
	_, err = pgx.ForEachRow(rows, []any{&name, &kind, &member}, func() error {
		m := out[name]
		switch kind {
		case "person":
			m.People = append(m.People, member)
		case "source":
			m.Sources = append(m.Sources, member)
		}
		out[name] = m
		return nil
	})
	return out, err
}

func (t *Tx) replaceGroups(ctx context.Context, b *Bundle) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM desk_groups`); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(b.Groups)) {
		g := b.Groups[name]
		if _, err := t.tx.Exec(ctx, `INSERT INTO desk_groups (name, revision, label) VALUES ($1, $2, $3)`,
			name, b.Revision, g.Label); err != nil {
			return err
		}
		people := make([]string, len(g.Members))
		for i, m := range g.Members {
			people[i] = strings.ToLower(m)
		}
		if _, err := t.tx.Exec(ctx, `
			INSERT INTO desk_group_members (group_name, kind, member)
			SELECT $1, 'person', unnest($2::text[])
			UNION SELECT $1, 'source', unnest($3::text[])`, name, people, g.Sources); err != nil {
			return fmt.Errorf("desk: group %s: %w", name, err)
		}
	}
	// Who watches each type, for the visibility of its tickets. The rows of the previous
	// set went with its groups.
	for _, rt := range b.Types {
		if _, err := t.tx.Exec(ctx, `INSERT INTO desk_type_watchers (type_key, group_name)
			SELECT DISTINCT $1::text, unnest($2::text[])`, rt.Key, rt.Watchers); err != nil {
			return fmt.Errorf("desk: watchers of %s: %w", rt.Key, err)
		}
	}
	return nil
}

func changedGroups(before, after map[string]Members) []GroupChange {
	all := maps.Clone(before)
	maps.Copy(all, after)
	var out []GroupChange
	for _, name := range slices.Sorted(maps.Keys(all)) {
		b, was := before[name]
		a, is := after[name]
		if was != is || !slices.Equal(b.People, a.People) || !slices.Equal(b.Sources, a.Sources) {
			out = append(out, GroupChange{Name: name, Before: b, After: a})
		}
	}
	return out
}
