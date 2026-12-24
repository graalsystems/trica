package desk_test

import (
	"context"
	"errors"
	"testing"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// An account that presents an address another account holds gets nothing of it through the
// calls the assistant endpoint makes either, and still reads what it filed itself.
func TestAnAddressHeldByAnotherAccountOpensNoOtherDoor(t *testing.T) {
	e, _ := newEngine(t)
	ctx := context.Background()
	holder := signedIn(alice)
	ticket := file(t, e, hardware("screen"), holder)

	newcomer := signedIn(alice)
	newcomer.Subject = "user:newcomer"
	newcomer.Delegated = true // a token exchanged for them, as an assistant holds
	by := desk.Viewer{Principal: newcomer}

	if _, err := e.Visible(ctx, ticket.Key, by); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("visible: %v", err)
	}
	if _, err := e.View(ctx, ticket.Key, by); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("view: %v", err)
	}
	for _, mine := range []bool{false, true} {
		got, total, err := e.Search(ctx, by, desk.SearchFilter{TicketFilter: desk.TicketFilter{Mine: mine}}, 10, 0)
		if err != nil || total != 0 || len(got) != 0 {
			t.Errorf("search, mine %v: %d of %d, %v", mine, len(got), total, err)
		}
	}
	if _, _, err := e.Note(ctx, ticket.Key, desk.NewNote{Body: "x", ExpectedVersion: ticket.Version, ActionKey: "k"}, by); !errors.Is(err, desk.ErrIdentityConflict) {
		t.Errorf("note: %v", err)
	}
	if who, err := e.Identify(ctx, by); err != nil || who.Email != "" || len(who.Groups) != 0 {
		t.Errorf("identify: %+v, %v", who, err)
	}

	// The account that holds the address loses nothing.
	if _, err := e.Visible(ctx, ticket.Key, desk.Viewer{Principal: holder}); err != nil {
		t.Errorf("the holder: %v", err)
	}
	if _, total, err := e.Search(ctx, desk.Viewer{Principal: holder}, desk.SearchFilter{TicketFilter: desk.TicketFilter{Mine: true}}, 10, 0); err != nil || total != 1 {
		t.Errorf("the holder's search: %d, %v", total, err)
	}
}
