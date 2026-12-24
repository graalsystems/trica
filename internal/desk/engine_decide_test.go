package desk_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

// line returns the line of a ticket held by or asked of a group.
func line(t *testing.T, e *desk.Engine, ticket, group string) desk.ApprovalLine {
	t.Helper()
	lines, err := e.Store.Approvals(context.Background(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if l.Group == group {
			return l
		}
	}
	t.Fatalf("no line of group %s", group)
	return desk.ApprovalLine{}
}

// decide is p deciding the line of a group.
func decide(t *testing.T, e *desk.Engine, ticket, group string, v desk.Verdict, reason string, p *auth.Principal) (*desk.Ticket, error) {
	t.Helper()
	return e.Decide(context.Background(), ticket, line(t, e, ticket, group).ID, v, reason, p)
}

func approve(t *testing.T, e *desk.Engine, ticket, group, email string) *desk.Ticket {
	t.Helper()
	got, err := decide(t, e, ticket, group, desk.Approve, "", signedIn(email))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// refused checks that each person is refused the line of a group, and that it writes
// nothing.
func refused(t *testing.T, e *desk.Engine, s *store.Store, ticket, group string, want error, emails ...string) {
	t.Helper()
	before := written(t, s)
	for _, email := range emails {
		for _, v := range []desk.Verdict{desk.Approve, desk.Reject} {
			if _, err := decide(t, e, ticket, group, v, "no", signedIn(email)); !errors.Is(err, want) {
				t.Errorf("%s on %s (%s): %v, want %v", email, group, v, err, want)
			}
		}
	}
	if after := written(t, s); after != before {
		t.Errorf("a refused decision wrote: %q then %q", before, after)
	}
}

func events(t *testing.T, s *store.Store, ticket string) []string {
	t.Helper()
	var out []string
	if err := s.Pool.QueryRow(context.Background(), `SELECT array_agg(kind ORDER BY id) FROM desk_events WHERE ticket_id = $1`,
		ticket).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStagesRunInOrder(t *testing.T) {
	e, s := newEngine(t)
	var opened []string
	e.Opened = func(_ context.Context, _ *desk.Tx, ticket *desk.Ticket) error {
		opened = append(opened, ticket.State)
		return nil
	}
	tk := file(t, e, licence("assistant-premium"), signedIn(alice))

	// The second stage is not asked for yet.
	refused(t, e, s, tk.ID, "technical-direction", desk.ErrNotRequested, techLead)

	got, err := decide(t, e, tk.ID, "purchasing", desk.Approve, "  within budget ", signedIn(buyer1))
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "awaiting_approval" || got.Version != 2 || len(opened) != 0 {
		t.Errorf("after the first stage: %+v, opened %v", got, opened)
	}
	first := line(t, e, tk.ID, "purchasing")
	if first.State != "approved" || first.DecidedByEmail != buyer1 || first.DecidedByActor != "user:"+buyer1 ||
		first.DecidedByName != "N "+buyer1 || first.DecidedAt == nil || first.Comment != "within budget" ||
		first.FormDigest != tk.FormDigest || first.Holder != "" {
		t.Errorf("decided line: %+v", first)
	}
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing approved", "2 technical-direction requested technical-direction"}) {
		t.Error(p)
	}
	refused(t, e, s, tk.ID, "purchasing", desk.ErrAlreadyDecided, buyer2)

	got = approve(t, e, tk.ID, "technical-direction", techLead)
	if got.State != "open" || !slices.Equal(opened, []string{"open"}) {
		t.Errorf("after the last stage: %+v, opened %v", got, opened)
	}
	if line(t, e, tk.ID, "technical-direction").FormDigest != tk.FormDigest {
		t.Error("the second decision does not name what it was taken on")
	}
	want := []string{"ticket.created", "approval.requested", "approval.approved", "approval.requested", "approval.approved", "ticket.open", "task.open"}
	if ev := events(t, s, tk.ID); !slices.Equal(ev, want) {
		t.Error(ev)
	}
}

func TestLinesOfAStageRunSideBySide(t *testing.T) {
	e, _ := newEngine(t)
	sub := desk.Submission{Type: "other-purchase", Via: desk.ViaPortal,
		Answers: map[string]any{"what": "a camera", "estimate": float64(100)}}
	tk := file(t, e, sub, signedIn(alice))
	// The order does not matter.
	if got := approve(t, e, tk.ID, "technical-direction", techLead); got.State != "awaiting_approval" {
		t.Error(got.State)
	}
	if got := approve(t, e, tk.ID, "purchasing-under-500", buyer1); got.State != "open" {
		t.Error(got.State)
	}
}

func TestOneRejectionRejects(t *testing.T) {
	e, s := newEngine(t)
	opened := 0
	e.Opened = func(context.Context, *desk.Tx, *desk.Ticket) error { opened++; return nil }
	tk := file(t, e, licence("assistant-premium"), signedIn(alice))

	var bad *desk.InvalidForm
	for name, c := range map[string]struct {
		v      desk.Verdict
		reason string
		field  string
	}{
		"no reason":           {desk.Reject, "  ", "reason"},
		"a reason too long":   {desk.Approve, strings.Repeat("a", 2001), "reason"},
		"no such verdict":     {"later", "x", "verdict"},
		"a control character": {desk.Reject, "a\x00", "reason"},
	} {
		if _, err := decide(t, e, tk.ID, "purchasing", c.v, c.reason, signedIn(buyer1)); !errors.As(err, &bad) || bad.Errors[0].Field != c.field {
			t.Errorf("%s: %v", name, err)
		}
	}

	got, err := decide(t, e, tk.ID, "purchasing", desk.Reject, "not this year", signedIn(buyer1))
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "rejected" || opened != 0 {
		t.Error(got.State, opened)
	}
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing rejected", "2 technical-direction cancelled"}) {
		t.Error(p)
	}
	if l := line(t, e, tk.ID, "purchasing"); l.Comment != "not this year" || l.FormDigest != tk.FormDigest {
		t.Errorf("%+v", l)
	}
	refused(t, e, s, tk.ID, "technical-direction", desk.ErrAlreadyDecided, techLead)
	if ev := events(t, s, tk.ID); ev[len(ev)-1] != "ticket.rejected" {
		t.Error(ev)
	}
	// The reason is erasable text: it is in no event and not in the audit log.
	var copies int
	if err := s.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM desk_events WHERE data::text LIKE '%year%')
		+ (SELECT count(*) FROM audit_log WHERE details::text LIKE '%year%')`).Scan(&copies); err != nil || copies != 0 {
		t.Error(copies, err)
	}
}

func TestOnlyAPersonAtAKeyboardDecides(t *testing.T) {
	e, s := newEngine(t)
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	id := line(t, e, tk.ID, "purchasing").ID
	before := written(t, s)
	exchanged := signedIn(buyer1)
	exchanged.Interactive, exchanged.Delegated = false, true
	otherClient := signedIn(buyer1)
	otherClient.Interactive = false
	token := signedIn(buyer1)
	token.Kind = auth.KindToken
	noAddress := signedIn(buyer1)
	noAddress.Email = ""
	for name, c := range map[string]struct {
		p    *auth.Principal
		want error
	}{
		"nobody":              {nil, desk.ErrHumanOnly},
		"an API token":        {token, desk.ErrHumanOnly},
		"an exchanged token":  {exchanged, desk.ErrHumanOnly},
		"another client":      {otherClient, desk.ErrHumanOnly},
		"no verified address": {noAddress, desk.ErrIdentityIncomplete},
	} {
		if _, err := e.Decide(context.Background(), tk.ID, id, desk.Approve, "", c.p); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if after := written(t, s); after != before {
		t.Errorf("a refused decision wrote: %q then %q", before, after)
	}
}

func TestWhoMayDecide(t *testing.T) {
	e, s := newEngine(t)
	// A purchase under 500 filed by the office for a buyer: both members of the line's
	// group are out, so the first fallback holds it, without them.
	sub := hardware("screen")
	sub.For = &desk.Beneficiary{Email: buyer1}
	tk := file(t, e, sub, signedIn(admin1))
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing-under-500 requested purchasing"}) {
		t.Fatal(p)
	}
	refused(t, e, s, tk.ID, "purchasing-under-500", desk.ErrNotEligible,
		admin1,              // the filer, of the line's group
		buyer1,              // the requester, of both groups
		alice,               // in no group
		techLead,            // of another group
		"chief@example.com", // a later fallback while an earlier one has somebody
	)
	approve(t, e, tk.ID, "purchasing-under-500", "  Buyer.Two@Example.com ")

	// An account that filed stays out under another address, for itself or for another.
	for _, beneficiary := range []*desk.Beneficiary{nil, {Email: "new.person@example.com"}} {
		sub = hardware("screen")
		sub.For = beneficiary
		tk = file(t, e, sub, signedIn(admin1))
		moved := signedIn(buyer1)
		moved.Subject = "user:" + admin1
		// As once an administrator gave this account the address.
		unbind(t, s)
		if _, err := decide(t, e, tk.ID, "purchasing-under-500", desk.Approve, "", moved); !errors.Is(err, desk.ErrNotEligible) {
			t.Error("the filing account:", err)
		}
	}
}

// unbind forgets which account presented which address.
func unbind(t *testing.T, s *store.Store) {
	t.Helper()
	if _, err := s.Pool.Exec(context.Background(), `DELETE FROM desk_identities`); err != nil {
		t.Fatal(err)
	}
}

// buyerInBoth puts a buyer in the technical direction too.
var buyerInBoth = [3]string{"groups.yaml", "members: [tech.lead@example.com, ops.one@example.com]",
	"members: [tech.lead@example.com, buyer.one@example.com]"}

func TestOnePersonDecidesOneLine(t *testing.T) {
	e, s := newEngine(t, buyerInBoth)
	sub := desk.Submission{Type: "other-purchase", Via: desk.ViaPortal,
		Answers: map[string]any{"what": "a camera", "estimate": float64(100)}}
	tk := file(t, e, sub, signedIn(alice))
	approve(t, e, tk.ID, "purchasing-under-500", buyer1)
	refused(t, e, s, tk.ID, "technical-direction", desk.ErrNotEligible, buyer1)
	// Neither the same account under another address, nor another account with the same.
	for _, other := range []*auth.Principal{
		{Subject: "user:" + buyer1, Kind: auth.KindUser, Email: techLead, Interactive: true},
		{Subject: "user:second", Kind: auth.KindUser, Email: buyer1, Interactive: true},
	} {
		// The rule of the decision, whoever the address is bound to (identity.go).
		unbind(t, s)
		if _, err := decide(t, e, tk.ID, "technical-direction", desk.Approve, "", other); !errors.Is(err, desk.ErrNotEligible) {
			t.Errorf("%s / %s: %v", other.Subject, other.Email, err)
		}
	}
	unbind(t, s)
	approve(t, e, tk.ID, "technical-direction", techLead)
}

// A decision takes its decider out of the lines that follow, which may move to a fallback.
func TestADecisionMovesTheNextLineToItsFallback(t *testing.T) {
	s := testdb.New(t)
	unchecked(t, s, 1,
		[3]string{"groups.yaml", "members: [tech.lead@example.com, ops.one@example.com]", "members: [buyer.one@example.com]"})
	e := &desk.Engine{Store: &desk.Store{DB: s}}
	tk := file(t, e, licence("assistant-premium"), signedIn(alice))
	approve(t, e, tk.ID, "purchasing", buyer1)
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing approved", "2 technical-direction requested direction"}) {
		t.Fatal(p)
	}
	approve(t, e, tk.ID, "technical-direction", "chief@example.com")
}

// Membership is that of the moment of the decision. An activation says at once who holds
// each line, and what nobody may decide is blocked until the groups change again.
func TestMembershipIsReadWhenDeciding(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	var told []string
	e.Blocked = func(_ context.Context, _ *desk.Tx, ticket *desk.Ticket, l desk.ApprovalLine) error {
		told = append(told, ticket.Key+" "+l.Group)
		return nil
	}
	load := func(edits ...[3]string) {
		t.Helper()
		l := newLoader(s, definitions(t, edits...))
		l.OnActivate = e.Reassess
		if a, err := l.Load(ctx, "system:test"); err != nil || a == nil {
			t.Fatal(a, err)
		}
	}
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	replaced := [3]string{"groups.yaml", "members: [buyer.one@example.com, buyer.two@example.com]",
		"members: [buyer.three@example.com, buyer.four@example.com]"}
	load(revision("2"), replaced)
	refused(t, e, s, tk.ID, "purchasing", desk.ErrNotEligible, buyer1, buyer2)

	// The group and its fallback are emptied of anybody who may: only a validator that
	// is not asked lets this through.
	unchecked(t, s, 3, [3]string{"groups.yaml", "members: [buyer.one@example.com, buyer.two@example.com]", "members: [some.one@example.com]"},
		[3]string{"groups.yaml", "members: [chief@example.com, deputy@example.com]", "members: [some.one@example.com]"})
	reassess := func(revision int) {
		t.Helper()
		if err := e.Store.Write(ctx, func(tx *desk.Tx) error {
			return e.Reassess(ctx, tx, desk.Activation{Actor: "system:test", Revision: revision})
		}); err != nil {
			t.Fatal(err)
		}
	}
	reassess(3)
	reassess(3)
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing requested BLOCKED"}) {
		t.Fatal(p)
	}
	if !slices.Equal(told, []string{tk.Key + " purchasing"}) {
		t.Error("told", told)
	}
	refused(t, e, s, tk.ID, "purchasing", desk.ErrNotEligible, alice)

	load(revision("4"))
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing requested purchasing"}) {
		t.Fatal(p)
	}
	if ev := events(t, s, tk.ID); ev[len(ev)-1] != "approval.unblocked" {
		t.Error(ev)
	}
	approve(t, e, tk.ID, "purchasing", buyer2)
}

func TestDecisionsOnWhatIsNotThere(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	a := file(t, e, hardware("laptop-a"), signedIn(alice))
	b := file(t, e, hardware("laptop-a"), signedIn(alice))
	other := line(t, e, b.ID, "purchasing").ID
	for name, ids := range map[string][2]string{
		"a line of another ticket": {a.ID, other},
		"an unknown ticket":        {"00000000-0000-0000-0000-000000000000", other},
		"not an identifier":        {"REQ-000001", other},
		"not a line identifier":    {a.ID, "1"},
	} {
		if _, err := e.Decide(ctx, ids[0], ids[1], desk.Approve, "", signedIn(buyer1)); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A ticket that no longer awaits approval takes no decision, whatever its lines say.
	if err := e.Store.Write(ctx, func(tx *desk.Tx) error {
		_, err := tx.SetState(ctx, a.ID, a.Version, desk.StateCancelled, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	refused(t, e, s, a.ID, "purchasing", desk.ErrTransition, buyer1)
	// Also when other lines would still be waiting, so that nothing else stops it.
	two := file(t, e, desk.Submission{Type: "other-purchase", Via: desk.ViaPortal,
		Answers: map[string]any{"what": "a camera", "estimate": float64(100)}}, signedIn(alice))
	if err := e.Store.Write(ctx, func(tx *desk.Tx) error {
		_, err := tx.SetState(ctx, two.ID, two.Version, desk.StateCancelled, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	refused(t, e, s, two.ID, "technical-direction", desk.ErrTransition, techLead)
	if _, err := e.Decide(ctx, two.ID, line(t, e, two.ID, "technical-direction").ID, desk.Approve, "", signedIn(techLead)); !errors.Is(err, desk.ErrTransition) {
		t.Error(err)
	}
}

func TestTheFormDecidedOnIsTheOneFiled(t *testing.T) {
	e, s := newEngine(t)
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	// The database refuses this change; it takes removing the guard to make it.
	for _, q := range []string{
		`ALTER TABLE desk_tickets DISABLE TRIGGER desk_tickets_frozen`,
		`UPDATE desk_tickets SET form = jsonb_set(form, '{item}', '"laptop-a-dev"')`,
	} {
		if _, err := s.Pool.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := decide(t, e, tk.ID, "purchasing", desk.Approve, "", signedIn(buyer1)); err == nil {
		t.Fatal("approved a form that was changed")
	}
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing requested purchasing"}) {
		t.Error(p)
	}
}

func TestAHookThatFailsUndoesTheDecision(t *testing.T) {
	e, s := newEngine(t)
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	e.Opened = func(context.Context, *desk.Tx, *desk.Ticket) error { return errors.New("no") }
	before := written(t, s)
	if _, err := decide(t, e, tk.ID, "purchasing", desk.Approve, "", signedIn(buyer1)); err == nil {
		t.Fatal("the error was swallowed")
	}
	if p := plan(t, e, tk.ID); written(t, s) != before || !slices.Equal(p, []string{"1 purchasing requested purchasing"}) {
		t.Error(p)
	}
}

func TestOneOfTwoSimultaneousDecisionsWins(t *testing.T) {
	e, _ := newEngine(t)
	for range 5 {
		tk := file(t, e, hardware("laptop-a"), signedIn(alice))
		id := line(t, e, tk.ID, "purchasing").ID
		errs := make(chan error, 2)
		for _, who := range []string{buyer1, buyer2} {
			go func() {
				_, err := e.Decide(context.Background(), tk.ID, id, desk.Approve, "", signedIn(who))
				errs <- err
			}()
		}
		a, b := <-errs, <-errs
		if a != nil {
			a, b = b, a
		}
		if a != nil || !errors.Is(b, desk.ErrAlreadyDecided) {
			t.Fatal(a, b)
		}
	}
}
