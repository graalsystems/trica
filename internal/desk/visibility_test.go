package desk_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// apart gives every way of seeing a ticket a group of its own, so that the matrix tells
// them apart.
var apart = [][3]string{
	{"groups.yaml", "groups:\n", `groups:
  filers: {label: {en: a}, members: [filer@example.com, other.filer@example.com]}
  first: {label: {en: a}, members: [first.one@example.com, first.two@example.com]}
  second: {label: {en: a}, members: [second.one@example.com, second.two@example.com]}
  doers: {label: {en: a}, members: [doer.one@example.com, doer.two@example.com]}
  handlers: {label: {en: a}, members: [handler.one@example.com, handler.two@example.com]}
  lookers: {label: {en: a}, members: [looker.one@example.com, looker.two@example.com]}
`},
	{"types.yaml", "types:\n", `types:
  - key: matrix
    kind: request
    title: {en: Matrix}
    filing: {by: [everyone], on_behalf: [filers]}
    fields:
      - {key: what, kind: text, required: true, label: {en: a}}
    approvals:
      - {stage: 1, group: first}
      - {stage: 2, group: second}
    tasks:
      - {key: do, kind: internal, group: doers}
    watchers: [lookers]
    routing: {group: handlers}
`},
}

var everybody = []string{
	"requester@example.com", "filer@example.com", "other.filer@example.com",
	"first.one@example.com", "first.two@example.com", "second.one@example.com", "second.two@example.com",
	"doer.one@example.com", "handler.one@example.com", "looker.one@example.com", alice,
}

// seesIt checks, for every person, that the ticket and the list agree on who sees it.
func seesIt(t *testing.T, e *desk.Engine, ticket string, want ...string) {
	t.Helper()
	ctx := context.Background()
	for _, email := range everybody {
		sees := slices.Contains(want, email)
		got, err := e.Store.TicketFor(ctx, ticket, viewer(email))
		switch {
		case sees && (err != nil || got.ID != ticket):
			t.Errorf("%s does not see it: %v", email, err)
		case !sees && !errors.Is(err, store.ErrNotFound):
			t.Errorf("%s sees it: %v", email, err)
		}
		list, err := e.Store.TicketsFor(ctx, viewer(email), 100)
		if err != nil {
			t.Fatal(err)
		}
		if listed := slices.ContainsFunc(list, func(k desk.Ticket) bool { return k.ID == ticket }); listed != sees {
			t.Errorf("%s: listed %v, want %v", email, listed, sees)
		}
	}
}

func TestVisibilityMatrix(t *testing.T) {
	e, s := newEngine(t, apart...)
	ctx := context.Background()
	submit := func() *desk.Ticket {
		return file(t, e, desk.Submission{Type: "matrix", Via: desk.ViaPortal, Answers: map[string]any{"what": "x"},
			For: &desk.Beneficiary{Email: "requester@example.com"}}, signedIn("filer@example.com"))
	}
	// Those who see the ticket whatever its state.
	always := []string{"requester@example.com", "filer@example.com", "handler.one@example.com", "looker.one@example.com"}
	with := func(more ...string) []string { return append(slices.Clone(always), more...) }

	first := submit()
	t.Run("the first stage is asked for", func(t *testing.T) {
		seesIt(t, e, first.ID, with("first.one@example.com", "first.two@example.com")...)
	})
	approve(t, e, first.ID, "first", "first.one@example.com")
	t.Run("the second stage is asked for", func(t *testing.T) {
		seesIt(t, e, first.ID, with("first.one@example.com", "second.one@example.com", "second.two@example.com")...)
	})
	approve(t, e, first.ID, "second", "second.one@example.com")
	t.Run("open, with a task", func(t *testing.T) {
		seesIt(t, e, first.ID, with("first.one@example.com", "second.one@example.com", "doer.one@example.com")...)
	})
	rejected := submit()
	if _, err := decide(t, e, rejected.ID, "first", desk.Reject, "no", signedIn("first.two@example.com")); err != nil {
		t.Fatal(err)
	}
	t.Run("rejected", func(t *testing.T) {
		seesIt(t, e, rejected.ID, with("first.two@example.com")...)
	})

	// Watching is of one type.
	elsewhere := file(t, e, hardware("screen"), signedIn(alice))
	if _, err := e.Store.TicketFor(ctx, elsewhere.ID, viewer("looker.one@example.com")); !errors.Is(err, store.ErrNotFound) {
		t.Error("a watcher of another type:", err)
	}
	// Holding a line, or having a task, on one ticket shows that ticket only.
	for _, email := range []string{"buyer.one@example.com", "doer.two@example.com"} {
		if _, err := e.Store.TicketFor(ctx, rejected.ID, viewer(email)); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", email, err)
		}
	}

	// A desk administrator sees everything.
	admin := desk.Viewer{Principal: signedIn(alice), DeskAdmin: true}
	for _, id := range []string{first.ID, rejected.ID, elsewhere.ID} {
		if _, err := e.Store.TicketFor(ctx, id, admin); err != nil {
			t.Error(err)
		}
	}
	list, err := e.Store.TicketsFor(ctx, admin, 100)
	if err != nil || len(list) != 3 || list[0].ID != elsewhere.ID || list[2].ID != first.ID {
		t.Error(list, err)
	}
	if one, err := e.Store.TicketsFor(ctx, admin, 1); err != nil || len(one) != 1 {
		t.Error(one, err)
	}

	// A program, an unverified address, and what is not there.
	token := signedIn("requester@example.com")
	token.Kind = auth.KindToken
	nameless := signedIn("")
	for name, c := range map[string]struct {
		p    *auth.Principal
		want error
	}{"a token": {token, desk.ErrHumanOnly}, "nobody": {nil, desk.ErrHumanOnly}, "no address": {nameless, desk.ErrIdentityIncomplete}} {
		by := desk.Viewer{Principal: c.p, DeskAdmin: true}
		if _, err := e.Store.TicketFor(ctx, first.ID, by); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := e.Store.TicketsFor(ctx, by, 10); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "REQ-000001"} {
		if _, err := e.Store.TicketFor(ctx, id, admin); !errors.Is(err, store.ErrNotFound) {
			t.Error(id, err)
		}
	}

	// Watchers are those of the definitions in force: taking a group off a type takes its
	// tickets from it.
	if _, err := newLoader(s, definitions(t, append(slices.Clone(apart), revision("2"),
		[3]string{"types.yaml", "watchers: [lookers]", "watchers: [doers]"})...)).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.TicketFor(ctx, rejected.ID, viewer("looker.one@example.com")); !errors.Is(err, store.ErrNotFound) {
		t.Error("a group no longer watching:", err)
	}
	if _, err := e.Store.TicketFor(ctx, rejected.ID, viewer("doer.one@example.com")); err != nil {
		t.Error("a group now watching:", err)
	}
}
