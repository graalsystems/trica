package desk_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

// newStore returns a desk store with one set of definitions, which tickets refer to.
func newStore(t *testing.T) *desk.Store {
	t.Helper()
	s := &desk.Store{DB: testdb.New(t)}
	if _, err := s.DB.Pool.Exec(context.Background(),
		`INSERT INTO desk_definitions (revision, digest, content) VALUES (1, 'sha256:' || repeat('a', 64), '{}')`); err != nil {
		t.Fatal(err)
	}
	return s
}

func filing(actor, key string) desk.NewTicket {
	return desk.NewTicket{
		Kind: desk.KindRequest, TypeKey: "standard-hardware", DefinitionRevision: 1, TypeDigest: "sha256:x",
		State: "awaiting_approval", Title: "A laptop", Form: map[string]any{"item": "laptop-a"},
		RequesterEmail: "Some.One@example.com", FiledByActor: actor, FiledVia: "portal", IdempotencyKey: key,
	}
}

func create(t *testing.T, s *desk.Store, n desk.NewTicket) (got *desk.Ticket, created bool, err error) {
	t.Helper()
	err = s.Write(context.Background(), func(tx *desk.Tx) error {
		got, created, err = tx.CreateTicket(context.Background(), n)
		return err
	})
	return got, created, err
}

func TestCreateTicket(t *testing.T) {
	s := newStore(t)
	first, created, err := create(t, s, filing("user:a", "k1"))
	if err != nil || !created {
		t.Fatal(created, err)
	}
	if first.Key != "REQ-000001" || first.Version != 1 || first.RequesterEmail != "some.one@example.com" {
		t.Errorf("first ticket: %+v", first)
	}

	t.Run("a retry returns the first ticket, even under newer definitions", func(t *testing.T) {
		n := filing("user:a", "k1")
		n.TypeDigest = "sha256:y"
		got, created, err := create(t, s, n)
		if err != nil || created || got.ID != first.ID {
			t.Fatal(got, created, err)
		}
	})
	t.Run("the same key for another request is refused", func(t *testing.T) {
		n := filing("user:a", "k1")
		n.Form = map[string]any{"item": "laptop-b"}
		if _, _, err := create(t, s, n); !errors.Is(err, desk.ErrIdempotencyReuse) {
			t.Fatal(err)
		}
	})
	t.Run("another actor may use the key, and an incident has its own prefix", func(t *testing.T) {
		n := filing("user:b", "k1")
		n.Kind = desk.KindIncident
		got, created, err := create(t, s, n)
		if err != nil || !created || !strings.HasPrefix(got.Key, "INC-") || got.ID == first.ID {
			t.Fatal(got, created, err)
		}
	})
	t.Run("without a key each filing is a ticket", func(t *testing.T) {
		a, _, err := create(t, s, filing("user:a", ""))
		if err != nil {
			t.Fatal(err)
		}
		b, _, err := create(t, s, filing("user:a", ""))
		if err != nil || a.ID == b.ID {
			t.Fatal(a, b, err)
		}
	})
}

func TestSetStateChecksTheVersion(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	first, _, err := create(t, s, filing("user:a", ""))
	if err != nil {
		t.Fatal(err)
	}
	set := func(id string, version int, state, hold string) (got *desk.Ticket, err error) {
		err = s.Write(ctx, func(tx *desk.Tx) error {
			got, err = tx.SetState(ctx, id, version, state, hold)
			return err
		})
		return got, err
	}
	got, err := set(first.ID, 1, "on_hold", "provider")
	if err != nil || got.Version != 2 || got.HoldReason != "provider" {
		t.Fatal(got, err)
	}
	if _, err := set(first.ID, 1, "cancelled", ""); !errors.Is(err, desk.ErrStaleVersion) {
		t.Errorf("an old version: %v", err)
	}
	if _, err := set("00000000-0000-0000-0000-000000000000", 1, "open", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown ticket: %v", err)
	}
	now, err := s.Ticket(ctx, first.ID)
	if err != nil || now.State != "on_hold" || now.Version != 2 {
		t.Fatal(now, err)
	}
}

func TestEventsHoldNoText(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tk, _, err := create(t, s, filing("user:a", ""))
	if err != nil {
		t.Fatal(err)
	}
	add := func(data map[string]any) error {
		return s.Write(ctx, func(tx *desk.Tx) error {
			_, err := tx.AddEvent(ctx, desk.Event{TicketID: tk.ID, Actor: "user:a", Kind: "comment.added", Data: data})
			return err
		})
	}
	if err := add(map[string]any{"comment": tk.ID, "length": 120, "public": true, "groups": []string{"purchasing"}}); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]map[string]any{
		"a sentence":          {"note": "my screen is broken"},
		"an address":          {"who": "some.one@example.com"},
		"a sentence in a key": {"my screen": 1},
		"a list with text":    {"groups": []string{"a b"}},
		"a nested value":      {"form": map[string]any{"a": "b"}},
	} {
		if err := add(data); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// An event identifier is given under the write lock, so a second writer waits for the
// first to commit: a reader that follows identifiers never sees a later one first.
func TestEventIdentifiersFollowTheCommitOrder(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tk, _, err := create(t, s, filing("user:a", ""))
	if err != nil {
		t.Fatal(err)
	}
	write := func(before, after chan struct{}, id *int64) error {
		return s.Write(ctx, func(tx *desk.Tx) error {
			var err error
			*id, err = tx.AddEvent(ctx, desk.Event{TicketID: tk.ID, Actor: "user:a", Kind: "ticket.created"})
			if before != nil {
				close(before)
				<-after
			}
			return err
		})
	}
	written, release := make(chan struct{}), make(chan struct{})
	var first, second int64
	errs := make(chan error, 2)
	go func() { errs <- write(written, release, &first) }()
	<-written
	done := make(chan struct{})
	go func() { errs <- write(nil, nil, &second); close(done) }()
	select {
	case <-done:
		t.Error("the second event was written while the first was not committed")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if second <= first {
		t.Errorf("identifiers %d then %d", first, second)
	}
}
