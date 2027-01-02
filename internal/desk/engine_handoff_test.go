package desk_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/desk/provider"
	"github.com/graalsystems/trica/internal/store"
)

// delivering is an adapter that delivers by itself.
type delivering struct{ provider.Manual }

func (delivering) Automatic() bool { return true }

var overGLPI = [3]string{"groups.yaml", "    adapter: manual\n", "    adapter: glpi\n    url: https://helpdesk.provider.example/apirest.php\n"}

// preview is the hand-off of a task as somebody reads it.
func preview(t *testing.T, e *desk.Engine, ticket, key, email string) *desk.Handoff {
	t.Helper()
	got, err := e.PreviewHandoff(context.Background(), ticket, task(t, e, ticket, key).ID, viewer(email))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func send(t *testing.T, e *desk.Engine, ticket, key, reference, email string) (*desk.Ticket, error) {
	t.Helper()
	p := preview(t, e, ticket, key, email)
	return e.Send(context.Background(), ticket, task(t, e, ticket, key).ID,
		desk.SendRequest{Digest: p.Request.Digest(), Reference: reference}, viewer(email))
}

// queued words the deliveries of the outbox.
func queued(t *testing.T, s *store.Store) string {
	t.Helper()
	var out string
	if err := s.Pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(channel || ' ' || template || ' ' || state || ' ' ||
		(payload->>'reference') || ' ' || (payload->>'provider'), ',' ORDER BY id), '') FROM desk_outbox WHERE channel = 'provider'`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheHandoffHoldsWhatIsShared(t *testing.T) {
	e, s := newEngine(t)
	sub := hardware("laptop-a")
	sub.Answers["old_device"] = "serial 4711"
	sub.Answers["delivery_site"] = "Second floor"
	tk := file(t, e, sub, signedIn(alice))
	approve(t, e, tk.ID, "purchasing", buyer1)
	// An adapter given to the server does not change a provider declared manual.
	e.Ports = map[string]provider.Port{"it-provider": delivering{}}
	before := written(t, s)
	got := preview(t, e, tk.ID, "provider-order", admin1)
	want := "Ticket: " + tk.Key + `
Request: Standard hardware
For: N some.one@example.com <some.one@example.com>

Model: Laptop A
Delivery site: Second floor

Attachments: none
`
	if got.Request.Body != want || got.Request.Title != "Standard hardware" || got.Request.Reference != tk.Key+"/2" ||
		got.Provider != "it-provider" || got.Automatic || got.NewTicketURL != "https://helpdesk.provider.example/new" {
		t.Errorf("%+v", got)
	}
	// Neither the reason, the entity, the old device, the price nor who approved.
	for _, private := range []string{"4711", "eplacement", "France", "1400", "buyer"} {
		if strings.Contains(got.Request.Body+got.Request.Title, private) {
			t.Error("leaks", private)
		}
	}
	if written(t, s) != before {
		t.Error("a preview wrote")
	}
	// A provider since taken out of the definitions keeps what the ticket was filed with.
	unchecked(t, s, 2, [3]string{"groups.yaml", "  it-provider:\n", "  another-provider:\n"})
	if later := preview(t, e, tk.ID, "provider-order", admin1); later.NewTicketURL != got.NewTicketURL || later.Request != got.Request {
		t.Errorf("%+v", later)
	}
}

// What the form says is worded from the revision it was filed under.
func TestSharedAnswersOfEveryKind(t *testing.T) {
	shared := [3]string{"types.yaml", "types:\n", `types:
  - key: every
    kind: request
    title: {en: Every}
    filing: {by: [everyone], on_behalf: [office-admin]}
    fields:
      - {key: short, kind: text, label: {en: Short}, share_with_provider: true}
      - {key: one, kind: choice, options: [{key: x, label: {en: The X}}, y], label: {en: One}, share_with_provider: true}
      - {key: many, kind: multi_choice, options: [{key: x, label: {en: The X}}, y], label: {en: Many}, share_with_provider: true}
      - {key: count, kind: number, label: {en: Count}, share_with_provider: true}
      - {key: sum, kind: amount, currency: EUR, label: {en: Sum}, share_with_provider: true}
      - {key: day, kind: date, label: {en: Day}, share_with_provider: true}
      - {key: sure, kind: boolean, label: {en: Sure}, share_with_provider: true}
      - {key: unanswered, kind: text, label: {en: Unanswered}, share_with_provider: true}
      - {key: private, kind: text, label: {en: Private}}
    tasks:
      - {key: out, kind: external, provider: it-provider, send: on_click, group: office-admin}
`}
	e, s := newEngine(t, shared)
	tk := file(t, e, desk.Submission{Type: "every", Via: desk.ViaPortal,
		For: &desk.Beneficiary{Name: "Next Month", ArrivalDate: "2030-02-01", Entity: "fr"},
		Answers: map[string]any{"short": "s", "one": "x", "many": []any{"y", "x"}, "count": float64(3),
			"sum": float64(1205), "day": "2030-03-04", "sure": false, "private": "secret"}}, signedIn(admin1))
	// A later set renames what was filed.
	if _, err := newLoader(s, definitions(t, shared, revision("2"), [3]string{"types.yaml", "label: {en: Short}", "label: {en: Renamed}"})).
		Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	want := "Ticket: " + tk.Key + `
Request: Every
For: Next Month
Arrives: 2030-02-01
Entity: fr

Short: s
One: The X
Many: The X, y
Count: 3
Sum: 12.05 EUR
Day: 2030-03-04
Sure: no

Attachments: none
`
	if got := preview(t, e, tk.ID, "out", admin2); got.Request.Body != want {
		t.Errorf("got:\n%s", got.Request.Body)
	}
}

func TestAPersonSendsByHand(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	tk := ordered(t, e, "fr", "")
	p := preview(t, e, tk.ID, "provider-order", admin1)
	got, err := send(t, e, tk.ID, "provider-order", "", admin1)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "open" || got.Version != tk.Version+1 {
		t.Errorf("%+v", got)
	}
	sent := task(t, e, tk.ID, "provider-order")
	if sent.State != "waiting_external" || sent.HandedAt == nil || sent.HandoffText != p.Request.Body || sent.ExternalRef != "" {
		t.Errorf("sent, reference pending: %+v", sent)
	}
	if q := queued(t, s); q != "" {
		t.Error("a delivery by hand was queued:", q)
	}
	// Once.
	if _, err := e.Send(ctx, tk.ID, sent.ID, desk.SendRequest{Digest: p.Request.Digest()}, viewer(admin1)); !errors.Is(err, desk.ErrTransition) {
		t.Error("sent twice:", err)
	}
	if _, err := e.PreviewHandoff(ctx, tk.ID, sent.ID, viewer(admin1)); !errors.Is(err, desk.ErrTransition) {
		t.Error("previewed once sent:", err)
	}

	for _, ref := range []string{"abc", "1234567890", ""} {
		var bad *desk.InvalidForm
		if _, err := e.SetReference(ctx, tk.ID, sent.ID, ref, viewer(admin2)); !errors.As(err, &bad) || bad.Errors[0].Field != "reference" {
			t.Errorf("%q: %v", ref, err)
		}
	}
	got, err = e.SetReference(ctx, tk.ID, sent.ID, " 512 ", viewer(admin2))
	if err != nil || got.Version != tk.Version+2 {
		t.Fatal(got, err)
	}
	sent = task(t, e, tk.ID, "provider-order")
	if sent.ExternalRef != "512" || sent.ExternalURL != "https://helpdesk.provider.example/ticket/512" || sent.State != "waiting_external" {
		t.Errorf("%+v", sent)
	}
	ev := events(t, s, tk.ID)
	if !slices.Equal(ev[len(ev)-2:], []string{"task.waiting_external", "task.referenced"}) {
		t.Error(ev)
	}
	var copies int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM desk_events WHERE data::text LIKE '%Laptop%'`).Scan(&copies); err != nil || copies != 0 {
		t.Error(copies, err)
	}
	// The provider is done: the task is.
	complete(t, e, tk.ID, "provider-order", admin1)

	// With the reference at hand, one gesture.
	other := ordered(t, e, "fr", "")
	if _, err := send(t, e, other.ID, "provider-order", "77", admin1); err != nil {
		t.Fatal(err)
	}
	if sent = task(t, e, other.ID, "provider-order"); sent.ExternalRef != "77" || sent.ExternalURL == "" {
		t.Errorf("%+v", sent)
	}
}

func TestOnlyAPersonAtAKeyboardSends(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	tk := ordered(t, e, "fr", "")
	id := task(t, e, tk.ID, "provider-order").ID
	digest := preview(t, e, tk.ID, "provider-order", admin1).Request.Digest()
	before := states(t, s) + queued(t, s)
	exchanged := signedIn(admin1)
	exchanged.Interactive, exchanged.Delegated = false, true
	token := signedIn(admin1)
	token.Kind = auth.KindToken
	nameless := signedIn("")
	root := desk.Viewer{Principal: signedIn(techLead), DeskAdmin: true}
	for name, c := range map[string]struct {
		ticket, task string
		send         desk.SendRequest
		by           desk.Viewer
		want         error
	}{
		"nobody":              {tk.ID, id, desk.SendRequest{Digest: digest}, desk.Viewer{}, desk.ErrHumanOnly},
		"an API token":        {tk.ID, id, desk.SendRequest{Digest: digest}, desk.Viewer{Principal: token}, desk.ErrHumanOnly},
		"an exchanged token":  {tk.ID, id, desk.SendRequest{Digest: digest}, desk.Viewer{Principal: exchanged}, desk.ErrHumanOnly},
		"no verified address": {tk.ID, id, desk.SendRequest{Digest: digest}, desk.Viewer{Principal: nameless}, desk.ErrIdentityIncomplete},
		"the requester":       {tk.ID, id, desk.SendRequest{Digest: digest}, viewer(alice), desk.ErrNotAllowed},
		"an administrator":    {tk.ID, id, desk.SendRequest{Digest: digest}, root, desk.ErrNotAllowed},
		"a stranger":          {tk.ID, id, desk.SendRequest{Digest: digest}, viewer(ops1), store.ErrNotFound},
		"an internal task":    {tk.ID, task(t, e, tk.ID, "record-purchase").ID, desk.SendRequest{Digest: digest}, viewer(admin1), store.ErrNotFound},
		"not an identifier":   {tk.ID, "2", desk.SendRequest{Digest: digest}, viewer(admin1), store.ErrNotFound},
		"another text":        {tk.ID, id, desk.SendRequest{Digest: "sha256:0"}, viewer(admin1), desk.ErrHandoffChanged},
		"no text read":        {tk.ID, id, desk.SendRequest{}, viewer(admin1), desk.ErrHandoffChanged},
	} {
		if _, err := e.Send(ctx, c.ticket, c.task, c.send, c.by); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	var bad *desk.InvalidForm
	for field, r := range map[string]desk.SendRequest{
		"attachments": {Digest: digest, Attachments: []string{"a"}},
		"reference":   {Digest: digest, Reference: "no way"},
	} {
		if _, err := e.Send(ctx, tk.ID, id, r, viewer(admin1)); !errors.As(err, &bad) || bad.Errors[0].Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	// Reading the text and typing a reference are a person's too.
	for name, c := range map[string]struct {
		by   desk.Viewer
		want error
	}{
		"an API token":  {desk.Viewer{Principal: token}, desk.ErrHumanOnly},
		"the requester": {viewer(alice), desk.ErrNotAllowed},
		"a stranger":    {viewer(ops1), store.ErrNotFound},
	} {
		if _, err := e.PreviewHandoff(ctx, tk.ID, id, c.by); !errors.Is(err, c.want) {
			t.Errorf("%s previews: %v", name, err)
		}
		if _, err := e.SetReference(ctx, tk.ID, id, "1", c.by); !errors.Is(err, c.want) {
			t.Errorf("%s types a reference: %v", name, err)
		}
	}
	for _, ids := range [][2]string{{"REQ-000001", id}, {tk.ID, "2"}} {
		if _, err := e.Send(ctx, ids[0], ids[1], desk.SendRequest{Digest: digest}, viewer(admin1)); !errors.Is(err, store.ErrNotFound) {
			t.Error(err)
		}
		if _, err := e.PreviewHandoff(ctx, ids[0], ids[1], viewer(admin1)); !errors.Is(err, store.ErrNotFound) {
			t.Error(err)
		}
		if _, err := e.SetReference(ctx, ids[0], ids[1], "1", viewer(admin1)); !errors.Is(err, store.ErrNotFound) {
			t.Error(err)
		}
	}
	if _, err := e.SetReference(ctx, tk.ID, id, "1", viewer(admin1)); !errors.Is(err, desk.ErrTransition) {
		t.Error("a reference before sending:", err)
	}
	if after := states(t, s) + queued(t, s); after != before {
		t.Errorf("a refusal wrote: %q then %q", before, after)
	}

	// A ticket that is no longer worked on hands nothing over.
	force(t, s, `UPDATE desk_tickets SET state = 'resolved' WHERE id = $1`, tk.ID)
	if _, err := e.Send(ctx, tk.ID, id, desk.SendRequest{Digest: digest}, viewer(admin1)); !errors.Is(err, desk.ErrTransition) {
		t.Error("on a resolved ticket:", err)
	}
}

// send: on_filing is the requester's click, or the filer's; send: on_click the group's only.
func TestWhoSendsFollowsTheSend(t *testing.T) {
	e, s := newEngine(t)
	broken := incident()
	broken.Answers["equipment"] = "computer"
	tk := file(t, e, broken, signedIn(alice))
	// Filing sends nothing.
	if k := task(t, e, tk.ID, "provider-repair"); k.State != "open" || k.HandedAt != nil || queued(t, s) != "" {
		t.Errorf("%+v", k)
	}
	if got := preview(t, e, tk.ID, "provider-repair", alice); !strings.Contains(got.Request.Body, "Symptom: black") {
		t.Error(got.Request.Body)
	}
	if _, err := send(t, e, tk.ID, "provider-repair", "", alice); err != nil {
		t.Error("the requester:", err)
	}

	broken.For = &desk.Beneficiary{Email: "new.person@example.com"}
	forThem := file(t, e, broken, signedIn(admin1))
	preview(t, e, forThem.ID, "provider-repair", "new.person@example.com")
	preview(t, e, forThem.ID, "provider-repair", admin1)

	// The filer who is not in the group of an on_click task does not send it.
	order := hardware("screen")
	order.For = &desk.Beneficiary{Email: "new.person@example.com"}
	ordered := file(t, e, order, signedIn(admin1))
	approve(t, e, ordered.ID, "purchasing-under-500", buyer1)
	if _, err := newLoader(s, definitions(t, revision("2"), [3]string{"groups.yaml",
		"members: [admin.one@example.com, admin.two@example.com]", "members: [admin.two@example.com, admin.three@example.com]"})).
		Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	id := task(t, e, ordered.ID, "provider-order").ID
	for _, email := range []string{admin1, "new.person@example.com"} {
		if _, err := e.PreviewHandoff(context.Background(), ordered.ID, id, viewer(email)); !errors.Is(err, desk.ErrNotAllowed) {
			t.Errorf("%s: %v", email, err)
		}
	}
	preview(t, e, ordered.ID, "provider-order", "admin.three@example.com")
	// Having filed it, one sends an on_filing task also outside its group.
	preview(t, e, forThem.ID, "provider-repair", admin1)
}

func TestTheDeskQueuesWhatItDelivers(t *testing.T) {
	e, s := newEngine(t, overGLPI)
	ctx := context.Background()
	// A provider whose adapter the server does not have is handed to by a person.
	alone := ordered(t, e, "fr", "")
	if p := preview(t, e, alone.ID, "provider-order", admin1); p.Automatic {
		t.Error("automatic without an adapter")
	}

	e.Ports = map[string]provider.Port{"it-provider": delivering{}}
	var tickets []*desk.Ticket
	for range 3 {
		tk := ordered(t, e, "fr", "")
		if !preview(t, e, tk.ID, "provider-order", admin1).Automatic {
			t.Fatal("not automatic")
		}
		var bad *desk.InvalidForm
		if _, err := send(t, e, tk.ID, "provider-order", "9", admin1); !errors.As(err, &bad) || bad.Errors[0].Field != "reference" {
			t.Error("a reference before delivery:", err)
		}
		if _, err := send(t, e, tk.ID, "provider-order", "", admin1); err != nil {
			t.Fatal(err)
		}
		tickets = append(tickets, tk)
	}
	row := func(tk *desk.Ticket, state string) string {
		return "provider handoff " + state + " " + tk.Key + "/2 it-provider"
	}
	want := row(tickets[0], "pending") + "," + row(tickets[1], "pending") + "," + row(tickets[2], "pending")
	if q := queued(t, s); q != want {
		t.Fatal(q)
	}
	var text int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM desk_outbox WHERE payload::text LIKE '%@%' OR payload::text LIKE '%Laptop%'`).
		Scan(&text); err != nil || text != 0 {
		t.Error("text in the outbox:", text, err)
	}

	// What is referenced by hand, done or cancelled is not delivered any more.
	if _, err := e.SetReference(ctx, tickets[0].ID, task(t, e, tickets[0].ID, "provider-order").ID, "5", viewer(admin1)); err != nil {
		t.Fatal(err)
	}
	force(t, s, `UPDATE desk_outbox SET state = 'failed' WHERE ticket_id = $1`, tickets[1].ID)
	complete(t, e, tickets[1].ID, "provider-order", admin1)
	if _, err := e.Cancel(ctx, tickets[2].ID, viewer(alice)); err != nil {
		t.Fatal(err)
	}
	want = row(tickets[0], "dead") + "," + row(tickets[1], "dead") + "," + row(tickets[2], "dead")
	if q := queued(t, s); q != want {
		t.Error(q)
	}
}

// A device is handed over by its four values, or the words, and never by its identifier; an
// object field that is not shared hands over nothing (ADR 0086).
func TestSharedObjectAnswerNeverHoldsTheIdentifier(t *testing.T) {
	shared := [3]string{"types.yaml", "types:\n", `types:
  - key: dev
    kind: request
    title: {en: Dev}
    filing: {by: [everyone], on_behalf: [office-admin]}
    fields:
      - {key: device, kind: object, source: requester_devices, label: {en: Device}, share_with_provider: true}
      - {key: kept, kind: object, source: requester_devices, label: {en: Kept back}}
    tasks:
      - {key: out, kind: external, provider: it-provider, send: on_click, group: office-admin}
`}
	e, _ := newEngine(t, shared)
	e.Inventory = &devices{by: map[string][]desk.Device{
		alice: {{ID: aliceLaptop, Name: "lap-a", Model: "Laptop 14", OS: "Windows 11", Serial: "S1"}},
	}}
	sub := func(device any) desk.Submission {
		return desk.Submission{Type: "dev", Via: desk.ViaPortal,
			Answers: map[string]any{"device": device, "kept": map[string]any{"id": aliceLaptop}}}
	}
	for name, c := range map[string]struct {
		answer map[string]any
		want   string
	}{
		"chosen": {map[string]any{"id": aliceLaptop}, "Device: lap-a, Laptop 14, Windows 11, S1\n"},
		"words":  {map[string]any{"text": "the grey one"}, "Device: the grey one\n"},
	} {
		tk := file(t, e, sub(c.answer), signedIn(alice))
		body := preview(t, e, tk.ID, "out", admin1).Request.Body
		if !strings.Contains(body, c.want) {
			t.Errorf("%s: %s", name, body)
		}
		if strings.Contains(body, aliceLaptop) || strings.Contains(body, "Kept back") || strings.Contains(body, "/objects/") {
			t.Errorf("%s: leaks: %s", name, body)
		}
	}
}
