package desk_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

func viewer(email string) desk.Viewer { return desk.Viewer{Principal: signedIn(email)} }

func tasks(t *testing.T, e *desk.Engine, ticket string) []desk.TicketTask {
	t.Helper()
	got, err := e.Store.Tasks(context.Background(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// work words the tasks of a ticket: seq key state.
func work(t *testing.T, e *desk.Engine, ticket string) []string {
	t.Helper()
	var out []string
	for _, k := range tasks(t, e, ticket) {
		out = append(out, fmt.Sprintf("%d %s %s", k.Seq, k.Key, k.State))
	}
	return out
}

func task(t *testing.T, e *desk.Engine, ticket, key string) desk.TicketTask {
	t.Helper()
	for _, k := range tasks(t, e, ticket) {
		if k.Key == key {
			return k
		}
	}
	t.Fatalf("no task %s", key)
	return desk.TicketTask{}
}

func complete(t *testing.T, e *desk.Engine, ticket, key, email string) *desk.Ticket {
	t.Helper()
	got, err := e.CompleteTask(context.Background(), ticket, task(t, e, ticket, key).ID, "", viewer(email))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// ordered is a hardware request with every answer that decides a task, approved.
func ordered(t *testing.T, e *desk.Engine, entity, old string) *desk.Ticket {
	t.Helper()
	sub := hardware("laptop-a")
	sub.Answers["entity"] = entity
	if old != "" {
		sub.Answers["old_device"] = old
	}
	tk := file(t, e, sub, signedIn(alice))
	return approve(t, e, tk.ID, "purchasing", buyer1)
}

func TestTasksFollowTheAnswers(t *testing.T) {
	e, s := newEngine(t)
	var atOpening []string
	e.Opened = func(_ context.Context, _ *desk.Tx, ticket *desk.Ticket) error {
		atOpening = append(atOpening, ticket.State)
		return nil
	}
	waiting := file(t, e, hardware("laptop-a"), signedIn(alice))
	if got := tasks(t, e, waiting.ID); len(got) != 0 {
		t.Fatal("tasks before the approval:", got)
	}

	home := ordered(t, e, "fr", "serial 12")
	want := []string{"1 record-purchase open", "2 provider-order open", "4 return-old-device open", "5 confirm-delivery open"}
	if got := work(t, e, home.ID); !slices.Equal(got, want) {
		t.Error(got)
	}
	away := ordered(t, e, "abroad", "")
	want = []string{"1 record-purchase open", "3 local-purchase open", "5 confirm-delivery open"}
	if got := work(t, e, away.ID); !slices.Equal(got, want) {
		t.Error(got)
	}
	order := task(t, e, home.ID, "provider-order")
	if order.Kind != desk.TaskExternal || order.Provider != "it-provider" || order.Group != "office-admin" || order.OpenedAt == nil {
		t.Errorf("%+v", order)
	}
	if record := task(t, e, home.ID, "record-purchase"); record.Kind != desk.TaskInternal || record.Provider != "" {
		t.Errorf("%+v", record)
	}
	if !slices.Equal(atOpening, []string{"open", "open"}) {
		t.Error(atOpening)
	}
	if ev := events(t, s, away.ID); !slices.Equal(ev[len(ev)-4:], []string{"ticket.open", "task.open", "task.open", "task.open"}) {
		t.Error(ev)
	}

	// A hook that fails takes the tasks with it.
	e.Opened = func(context.Context, *desk.Tx, *desk.Ticket) error { return errors.New("no") }
	if _, err := decide(t, e, waiting.ID, "purchasing", desk.Approve, "", signedIn(buyer1)); err == nil {
		t.Fatal("the error was swallowed")
	}
	if got := tasks(t, e, waiting.ID); len(got) != 0 {
		t.Error("tasks of a ticket that did not open:", got)
	}
}

// What is done is what was approved: the tasks and their conditions are those of the
// revision the ticket was filed under, whatever is in force when it opens.
func TestTasksComeFromTheRevisionFiledUnder(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	changed := []([3]string){revision("2"),
		{"types.yaml", "      - {key: record-purchase, kind: internal, group: office-admin}\n      - {key: provider-order",
			"      - {key: check-budget, kind: internal, group: office-admin}\n      - {key: provider-order"},
		{"types.yaml", "when: {equals: {entity: fr}}}", "when: {equals: {entity: abroad}}}"}}
	if _, err := newLoader(s, definitions(t, changed...)).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	approve(t, e, tk.ID, "purchasing", buyer1)
	want := []string{"1 record-purchase open", "2 provider-order open", "5 confirm-delivery open"}
	if got := work(t, e, tk.ID); !slices.Equal(got, want) {
		t.Error(got)
	}
	// A ticket filed now follows the new set.
	next := ordered(t, e, "fr", "")
	want = []string{"1 check-budget open", "5 confirm-delivery open"}
	if got := work(t, e, next.ID); !slices.Equal(got, want) {
		t.Error(got)
	}

	old, err := e.Store.Revision(ctx, 1)
	if err != nil || old.Revision != 1 || old.ActivatedAt.IsZero() || old.Bundle.Types[0].Tasks[0].Key != "record-purchase" {
		t.Fatal(old, err)
	}
	if _, err := e.Store.Revision(ctx, 9); !errors.Is(err, store.ErrNotFound) {
		t.Error(err)
	}
}

func TestAnIncidentGetsItsTasksAtFiling(t *testing.T) {
	e, _ := newEngine(t)
	broken := incident()
	broken.Answers["equipment"] = "computer"
	got := file(t, e, broken, signedIn(alice))
	if w := work(t, e, got.ID); got.State != "open" || !slices.Equal(w, []string{"1 provider-repair open"}) {
		t.Error(got.State, w)
	}
	// With no task to do, it stays open for its handling group.
	none := file(t, e, incident(), signedIn(alice))
	if w := work(t, e, none.ID); none.State != "open" || len(w) != 0 {
		t.Error(none.State, w)
	}
}

func TestTheLastTaskResolves(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	tk := ordered(t, e, "abroad", "")
	got, err := e.CompleteTask(ctx, tk.ID, task(t, e, tk.ID, "local-purchase").ID, "  bought at the corner shop ", viewer(admin1))
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "open" || got.Version != tk.Version+1 {
		t.Errorf("after one task: %+v", got)
	}
	done := task(t, e, tk.ID, "local-purchase")
	if done.State != "done" || done.ResultNote != "bought at the corner shop" || done.DoneByActor != "user:"+admin1 || done.DoneAt == nil {
		t.Errorf("%+v", done)
	}
	complete(t, e, tk.ID, "record-purchase", admin2)
	if got = complete(t, e, tk.ID, "confirm-delivery", admin1); got.State != "resolved" {
		t.Error(got.State)
	}
	ev := events(t, s, tk.ID)
	if !slices.Equal(ev[len(ev)-4:], []string{"task.done", "task.done", "task.done", "ticket.resolved"}) {
		t.Error(ev)
	}
	var copies int
	if err := s.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM desk_events WHERE data::text LIKE '%corner%')
		+ (SELECT count(*) FROM audit_log WHERE details::text LIKE '%corner%')`).Scan(&copies); err != nil || copies != 0 {
		t.Error(copies, err)
	}
}

// force writes a state the engine has no gesture for yet.
func force(t *testing.T, s *store.Store, q string, args ...any) {
	t.Helper()
	if _, err := s.Pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// states is what a refused gesture must leave as it found it.
func states(t *testing.T, s *store.Store) string {
	t.Helper()
	var out string
	if err := s.Pool.QueryRow(context.Background(), `SELECT concat_ws(' | ',
		(SELECT string_agg(state || ' ' || version, ',' ORDER BY key) FROM desk_tickets),
		(SELECT string_agg(state, ',' ORDER BY ticket_id, stage, line) FROM desk_approvals),
		(SELECT string_agg(state || coalesce(done_by_actor, ''), ',' ORDER BY ticket_id, seq) FROM desk_tasks),
		(SELECT count(*) FROM desk_events))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWhoCompletesATask(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	tk := ordered(t, e, "abroad", "")
	other := ordered(t, e, "abroad", "")
	id := task(t, e, tk.ID, "record-purchase").ID
	before := states(t, s)
	token := signedIn(admin1)
	token.Kind = auth.KindToken
	root := desk.Viewer{Principal: signedIn(techLead), DeskAdmin: true}
	for name, c := range map[string]struct {
		ticket, task, note string
		by                 desk.Viewer
		want               error
	}{
		"an API token":             {tk.ID, id, "", desk.Viewer{Principal: token, DeskAdmin: true}, desk.ErrHumanOnly},
		"the requester":            {tk.ID, id, "", viewer(alice), desk.ErrNotAllowed},
		"an administrator":         {tk.ID, id, "", root, desk.ErrNotAllowed},
		"a stranger":               {tk.ID, id, "", viewer(ops1), store.ErrNotFound},
		"a task of another ticket": {other.ID, id, "", viewer(admin1), store.ErrNotFound},
		"not a task identifier":    {tk.ID, "1", "", viewer(admin1), store.ErrNotFound},
		"not a ticket identifier":  {"REQ-000001", id, "", viewer(admin1), store.ErrNotFound},
	} {
		if _, err := e.CompleteTask(ctx, c.ticket, c.task, c.note, c.by); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	var bad *desk.InvalidForm
	if _, err := e.CompleteTask(ctx, tk.ID, id, strings.Repeat("a", 2001), viewer(admin1)); !errors.As(err, &bad) {
		t.Error(err)
	}
	if after := states(t, s); after != before {
		t.Errorf("a refusal wrote: %q then %q", before, after)
	}

	complete(t, e, tk.ID, "record-purchase", admin1)
	before = states(t, s)
	if _, err := e.CompleteTask(ctx, tk.ID, id, "", viewer(admin2)); !errors.Is(err, desk.ErrTransition) {
		t.Error("done twice:", err)
	}
	if after := states(t, s); after != before {
		t.Errorf("a second completion wrote: %q then %q", before, after)
	}
	// A ticket that is no longer worked on takes no work, even with tasks left open.
	force(t, s, `UPDATE desk_tickets SET state = 'resolved' WHERE id = $1`, tk.ID)
	before = states(t, s)
	next := task(t, e, tk.ID, "local-purchase").ID
	if _, err := e.CompleteTask(ctx, tk.ID, next, "", viewer(admin1)); !errors.Is(err, desk.ErrTransition) {
		t.Error("on a resolved ticket:", err)
	}
	if after := states(t, s); after != before {
		t.Errorf("a refusal wrote: %q then %q", before, after)
	}

	// Membership is that of the definitions in force.
	if _, err := newLoader(s, definitions(t, revision("2"), [3]string{"groups.yaml",
		"members: [admin.one@example.com, admin.two@example.com]", "members: [admin.two@example.com, admin.three@example.com]"})).
		Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	last := task(t, e, other.ID, "record-purchase").ID
	if _, err := e.CompleteTask(ctx, other.ID, last, "", viewer(admin1)); err == nil {
		t.Error("a member who left the group completed its task")
	}
	complete(t, e, other.ID, "record-purchase", "admin.three@example.com")
}

func TestTheRequesterCancels(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	cancel := func(ticket, email string) (*desk.Ticket, error) { return e.Cancel(ctx, ticket, viewer(email)) }

	// While it waits for approvals, its lines are cancelled with it.
	waiting := file(t, e, licence("assistant-premium"), signedIn(alice))
	got, err := cancel(waiting.ID, alice)
	if err != nil || got.State != "cancelled" {
		t.Fatal(got, err)
	}
	if p := plan(t, e, got.ID); !slices.Equal(p, []string{"1 purchasing cancelled", "2 technical-direction cancelled"}) {
		t.Error(p)
	}
	refused(t, e, s, got.ID, "purchasing", desk.ErrAlreadyDecided, buyer1)

	// Once open, the tasks not done are cancelled with it.
	open := ordered(t, e, "fr", "")
	complete(t, e, open.ID, "record-purchase", admin1)
	force(t, s, `UPDATE desk_tasks SET state = 'waiting_external' WHERE ticket_id = $1 AND key = 'provider-order'`, open.ID)
	if _, err := cancel(open.ID, alice); err != nil {
		t.Fatal(err)
	}
	want := []string{"1 record-purchase done", "2 provider-order cancelled", "5 confirm-delivery cancelled"}
	if w := work(t, e, open.ID); !slices.Equal(w, want) {
		t.Error(w)
	}
	if p := plan(t, e, open.ID); !slices.Equal(p, []string{"1 purchasing approved"}) {
		t.Error("a decision was lost:", p)
	}
	var from []string
	if err := s.Pool.QueryRow(ctx, `SELECT array_agg(data->>'from' ORDER BY id) FROM desk_events
		WHERE ticket_id = $1 AND kind = 'task.cancelled'`, open.ID).Scan(&from); err != nil || !slices.Equal(from, []string{"waiting_external", "open"}) {
		t.Error(from, err)
	}

	before := states(t, s)
	if _, err := cancel(open.ID, alice); !errors.Is(err, desk.ErrTransition) {
		t.Error("twice:", err)
	}
	if after := states(t, s); after != before {
		t.Errorf("a second cancellation wrote: %q then %q", before, after)
	}
	resolved := ordered(t, e, "abroad", "")
	for _, key := range []string{"record-purchase", "local-purchase", "confirm-delivery"} {
		complete(t, e, resolved.ID, key, admin1)
	}
	before = states(t, s)
	if _, err := cancel(resolved.ID, alice); !errors.Is(err, desk.ErrTransition) {
		t.Error("resolved:", err)
	}
	if after := states(t, s); after != before {
		t.Errorf("a refused cancellation wrote: %q then %q", before, after)
	}
}

func TestWhoMayCancel(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	sub := hardware("screen")
	sub.For = &desk.Beneficiary{Email: "new.person@example.com"}
	forThem := file(t, e, sub, signedIn(admin1))
	sub.For = &desk.Beneficiary{Name: "Next Month", ArrivalDate: "2030-02-01", Entity: "fr"}
	future := file(t, e, sub, signedIn(admin1))
	before := states(t, s)
	token := signedIn("new.person@example.com")
	token.Kind = auth.KindToken
	for name, c := range map[string]struct {
		ticket string
		by     desk.Viewer
		want   error
	}{
		"an API token":              {forThem.ID, desk.Viewer{Principal: token}, desk.ErrHumanOnly},
		"the filer for a colleague": {forThem.ID, viewer(admin1), desk.ErrNotAllowed},
		"an approver":               {forThem.ID, viewer(buyer1), desk.ErrNotAllowed},
		"an administrator":          {forThem.ID, desk.Viewer{Principal: signedIn(techLead), DeskAdmin: true}, desk.ErrNotAllowed},
		"a stranger":                {forThem.ID, viewer(alice), store.ErrNotFound},
		"another of the office":     {future.ID, viewer(admin2), desk.ErrNotAllowed},
		"not an identifier":         {"REQ-000001", viewer(admin1), store.ErrNotFound},
	} {
		if _, err := e.Cancel(ctx, c.ticket, c.by); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if after := states(t, s); after != before {
		t.Fatalf("a refused cancellation wrote: %q then %q", before, after)
	}
	if _, err := e.Cancel(ctx, forThem.ID, viewer("new.person@example.com")); err != nil {
		t.Error("the beneficiary:", err)
	}
	if _, err := e.Cancel(ctx, future.ID, viewer(admin1)); err != nil {
		t.Error("the filer of a future colleague:", err)
	}
}

// An activation needs no second connection while it holds its own: with one only, a desk
// activates.
func TestAnActivationNeedsOneConnection(t *testing.T) {
	url := testdb.NewURL(t)
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	s, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	narrow, err := store.Open(ctx, url+"&pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer narrow.Close()
	if a, err := newLoader(narrow, definitions(t)).Load(ctx, "system:test"); err != nil || a == nil {
		t.Fatal(a, err)
	}
}

// What was read of an activation that did not commit is not kept: its revision may be taken
// by another content.
func TestDefinitionsOfAFailedActivationAreNotKept(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	file(t, e, hardware("laptop-a"), signedIn(alice)) // something to reassess
	l := newLoader(s, definitions(t, revision("2")))
	l.OnActivate = func(ctx context.Context, tx *desk.Tx, a desk.Activation) error {
		if err := e.Reassess(ctx, tx, a); err != nil {
			return err
		}
		return errors.New("no")
	}
	if _, err := l.Load(ctx, "system:test"); err == nil {
		t.Fatal("activated")
	}
	if _, err := newLoader(s, definitions(t, revision("2"), [3]string{"types.yaml", "title: {en: Standard hardware,",
		"title: {en: Renamed hardware,"})).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	if got := file(t, e, hardware("laptop-a"), signedIn(alice)); !strings.HasPrefix(got.Title, "Renamed hardware") {
		t.Error(got.Title)
	}
}
