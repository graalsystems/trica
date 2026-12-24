package desk_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/desk/notify"
	"github.com/graalsystems/trica/internal/store"
)

const deskAdmin = "desk.admin@example.com"

// mailer is a worker that sends to a fake mail server.
type mailer struct {
	*desk.Worker
	smtp    *notify.FakeSMTP
	logs    bytes.Buffer
	results []string
	seen    int
	t       *testing.T
}

func newMailer(t *testing.T, e *desk.Engine) *mailer {
	t.Helper()
	f, err := notify.NewFakeSMTP(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	sender, err := notify.NewSMTP(notify.SMTP{Host: "127.0.0.1", Port: f.Port(), TLS: notify.TLSNone, From: "desk@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	m := &mailer{smtp: f, t: t}
	m.Worker = &desk.Worker{Engine: e, Mail: sender, Admins: []string{deskAdmin}, PublicURL: "https://desk.example.com/",
		Log:     slog.New(slog.NewTextHandler(&m.logs, nil)),
		Observe: func(channel, result string) { m.results = append(m.results, channel+" "+result) }}
	return m
}

// pass runs the worker and words the mails it sent: recipient and subject, sorted.
func (m *mailer) pass() []string {
	m.t.Helper()
	if err := m.Pass(context.Background()); err != nil {
		m.t.Fatal(err)
	}
	all := m.smtp.Received()
	var out []string
	for _, r := range all[m.seen:] {
		out = append(out, r.To+" "+r.Subject)
	}
	m.seen = len(all)
	slices.Sort(out)
	return out
}

func (m *mailer) want(what string, want ...string) {
	m.t.Helper()
	slices.Sort(want)
	if got := m.pass(); !slices.Equal(got, want) {
		m.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func mails(subject string, to ...string) []string {
	var out []string
	for _, a := range to {
		out = append(out, a+" "+subject)
	}
	return out
}

func eventCount(t *testing.T, s *store.Store, kind string) int {
	t.Helper()
	var n int
	if err := s.Pool.QueryRow(context.Background(), `SELECT count(*) FROM desk_events WHERE kind = $1`, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The text of a ticket is in no mail, no log, no audit entry, no event and no outbox row.
func TestMailCarriesALinkAndNoTicketText(t *testing.T) {
	const canary = "CANARY-7f3a"
	e, s := newEngine(t)
	m := newMailer(t, e)
	sub := desk.Submission{Type: "other-purchase", Via: desk.ViaPortal,
		Answers: map[string]any{"what": canary, "estimate": float64(100)}}
	tk := file(t, e, sub, signedIn(alice))
	requested := "[" + tk.Key + "] Your approval is requested"
	m.want("filing", append(mails(requested, admin1, buyer1), mails(requested, techLead, ops1)...)...)

	if _, err := decide(t, e, tk.ID, "technical-direction", desk.Approve, canary, signedIn(techLead)); err != nil {
		t.Fatal(err)
	}
	m.want("one of two decisions")
	approve(t, e, tk.ID, "purchasing-under-500", buyer1)
	m.want("approved", mails("["+tk.Key+"] Work to do", admin1, admin2)...)
	if _, err := e.CompleteTask(context.Background(), tk.ID, task(t, e, tk.ID, "record-purchase").ID, canary, viewer(admin1)); err != nil {
		t.Fatal(err)
	}
	m.want("resolved", alice+" ["+tk.Key+"] Resolved")

	for _, r := range m.smtp.Received() {
		if strings.Contains(r.Raw, canary) || !strings.Contains(r.Body, "https://desk.example.com/portal/tickets/"+tk.Key) ||
			!strings.Contains(r.Body, "Other purchase") {
			t.Errorf("mail: %s", r.Raw)
		}
	}
	// A failing delivery logs, and quotes neither the address nor the ticket.
	other := file(t, e, sub, signedIn(alice))
	m.smtp.Refuse(550)
	m.pass()
	if logs := m.logs.String(); !strings.Contains(logs, "code 550") || strings.Contains(logs, canary) || strings.Contains(logs, "@") {
		t.Error("logs:", logs)
	}
	var found int
	if err := s.Pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM desk_outbox o WHERE o::text LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM desk_events v WHERE v::text LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM audit_log a WHERE a::text LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM desk_outbox WHERE state <> 'pending' AND recipient IS NOT NULL)
		+ (SELECT count(*) FROM desk_outbox WHERE last_error LIKE '%@%')`, canary).Scan(&found); err != nil || found != 0 {
		t.Error("text or addresses left:", found, err, other.Key)
	}
}

func TestDeliveryIsRetriedThenGivenUp(t *testing.T) {
	e, s := newEngine(t)
	m := newMailer(t, e)
	file(t, e, licence("meetings-premium"), signedIn(alice))
	m.smtp.Refuse(451)
	now := func() { force(t, s, `UPDATE desk_outbox SET next_attempt_at = now() WHERE state = 'pending'`) }
	m.pass()
	// Not before its time.
	m.pass()
	if len(m.results) != 2 || m.results[0] != "email retried" {
		t.Fatal(m.results)
	}
	var waits float64
	if err := s.Pool.QueryRow(context.Background(), `SELECT extract(epoch FROM min(next_attempt_at) - now())::float8
		FROM desk_outbox WHERE state = 'pending'`).Scan(&waits); err != nil || waits < 50 || waits > 61 {
		t.Error("first wait:", waits, err)
	}
	for range 7 {
		now()
		m.pass()
	}
	var dead, pending int
	if err := s.Pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE state = 'dead' AND attempts = 8),
		count(*) FILTER (WHERE state = 'pending') FROM desk_outbox`).Scan(&dead, &pending); err != nil || dead != 2 || pending != 0 {
		t.Error(dead, pending, err)
	}
	if m.results[len(m.results)-1] != "email dead" || len(m.smtp.Received()) != 0 {
		t.Error(m.results)
	}
	left, blocked, oldest, err := e.Store.Backlog(context.Background())
	if err != nil || left != 0 || blocked != 0 || oldest != 0 {
		t.Error(left, blocked, oldest, err)
	}
}

func TestNoMailServerNoMail(t *testing.T) {
	e, s := newEngine(t)
	file(t, e, licence("meetings-premium"), signedIn(alice))
	if err := (&desk.Worker{Engine: e}).Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.Pool.QueryRow(context.Background(), `SELECT count(*) FROM desk_outbox
		WHERE state <> 'sent' OR recipient IS NOT NULL`).Scan(&left); err != nil || left != 0 {
		t.Error(left, err)
	}
}

func delayed(timeout string) [3]string {
	return [3]string{"types.yaml",
		`- {stage: 1, group: purchasing-under-500, when: {lt: {amount: 50000}}, fallback: [purchasing, direction]}`,
		`- {stage: 1, group: purchasing-under-500, when: {lt: {amount: 50000}}, fallback: [purchasing, direction], due_days: 4` + timeout + `}`}
}

// age moves the clock of the lines back by days.
func age(t *testing.T, s *store.Store, days int) {
	t.Helper()
	force(t, s, `UPDATE desk_approvals SET requested_at = requested_at - make_interval(days => $1),
		due_at = due_at - make_interval(days => $1), reminded_at = reminded_at - make_interval(days => $1)`, days)
}

func TestReminderFiresAtHalfTheDelayAndAtTheDueDate(t *testing.T) {
	e, s := newEngine(t, delayed(""))
	m := newMailer(t, e)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	m.pass()
	reminder := mails("["+tk.Key+"] Reminder: your approval is awaited", admin1, buyer1)
	for _, step := range []struct {
		days int
		want []string
	}{{1, nil}, {1, reminder}, {0, nil}, {1, nil}, {1, reminder}, {0, nil}, {30, nil}} {
		age(t, s, step.days)
		m.want("after", step.want...)
	}
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing-under-500 requested purchasing-under-500"}) {
		t.Error(p)
	}
}

func TestEscalationHandsTheLineOn(t *testing.T) {
	e, s := newEngine(t, delayed(", on_timeout: escalate"))
	m := newMailer(t, e)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	m.pass()
	requested := "[" + tk.Key + "] Your approval is requested"
	age(t, s, 5)
	m.want("first escalation", mails(requested, buyer1, buyer2)...)
	m.want("once")
	if p := plan(t, e, tk.ID); !slices.Equal(p, []string{"1 purchasing-under-500 requested purchasing"}) {
		t.Fatal(p)
	}
	// Who held it before holds it no more.
	refused(t, e, s, tk.ID, "purchasing-under-500", desk.ErrNotEligible, admin1)
	age(t, s, 5)
	m.want("second escalation", mails(requested, "chief@example.com", "deputy@example.com")...)
	// Nobody is left to hand it to: it waits, with a reminder.
	age(t, s, 5)
	m.want("nobody left", mails("["+tk.Key+"] Reminder: your approval is awaited", "chief@example.com", "deputy@example.com")...)
	if n := eventCount(t, s, "approval.escalated"); n != 2 {
		t.Error(n)
	}
	if got := approve(t, e, tk.ID, "purchasing-under-500", "chief@example.com"); got.State != "open" {
		t.Error(got.State)
	}
}

func TestTimeoutRejectsAndNeverApproves(t *testing.T) {
	e, s := newEngine(t, delayed(", on_timeout: reject"))
	m := newMailer(t, e)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	m.pass()
	age(t, s, 5)
	m.want("rejected", alice+" ["+tk.Key+"] Rejected")
	got, err := e.Store.Ticket(context.Background(), tk.ID)
	if err != nil || got.State != "rejected" || eventCount(t, s, "approval.approved") != 0 {
		t.Fatal(got, err)
	}
	if l := line(t, e, tk.ID, "purchasing-under-500"); l.State != "rejected" || l.DecidedByActor != "system:desk" || l.DecidedByEmail != "" {
		t.Errorf("%+v", l)
	}
}

func TestAResolvedTicketClosesAfterSevenDays(t *testing.T) {
	e, s := newEngine(t)
	tk := file(t, e, licence("meetings-premium"), signedIn(alice))
	approve(t, e, tk.ID, "purchasing-under-500", buyer1)
	complete(t, e, tk.ID, "provider-order", admin1)
	state := func(days int) string {
		force(t, s, `UPDATE desk_tickets SET resolved_at = now() - make_interval(days => $2) WHERE id = $1`, tk.ID, days)
		if err := e.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, err := e.Store.Ticket(context.Background(), tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.State
	}
	if got := state(6); got != "resolved" {
		t.Error(got)
	}
	if got := state(7); got != "closed" {
		t.Error(got)
	}
	if got := state(8); got != "closed" || eventCount(t, s, "ticket.closed") != 1 {
		t.Error(got)
	}
}

func TestATaskLeftOpenIsRemindedOnce(t *testing.T) {
	e, s := newEngine(t, [3]string{"types.yaml", "- {key: record-purchase, kind: internal, group: office-admin}",
		"- {key: record-purchase, kind: internal, group: office-admin, remind_after_days: 3}"})
	m := newMailer(t, e)
	tk := file(t, e, hardware("laptop-a"), signedIn(alice))
	approve(t, e, tk.ID, "purchasing", buyer1)
	m.pass()
	open := func(days int) {
		force(t, s, `UPDATE desk_tasks SET opened_at = now() - make_interval(days => $1)`, days)
	}
	open(2)
	m.want("not yet")
	open(3)
	m.want("after three days", mails("["+tk.Key+"] Reminder: a task is still open", admin1, admin2)...)
	open(30)
	m.want("once")
}

func TestABlockedLineIsToldToTheAdministrators(t *testing.T) {
	e, s := newEngine(t)
	unchecked(t, s, 2, [3]string{"groups.yaml", "members: [admin.one@example.com, buyer.one@example.com]", "members: []"},
		[3]string{"types.yaml", "fallback: [purchasing, direction]", "fallback: []"})
	m := newMailer(t, e)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	m.want("blocked", deskAdmin+" ["+tk.Key+"] Nobody can approve this request")
}

// An activation that changes who approves is told to who was and who is in those groups.
func TestAnActivationIsToldToTheApprovers(t *testing.T) {
	e, s := newEngine(t)
	m := newMailer(t, e)
	l := newLoader(s, definitions(t, revision("2"), replaceBuyer))
	l.OnActivate = e.Activated
	if _, err := l.Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	subject := "Service desk: approval groups changed"
	m.want("activation", mails(subject, buyer1, buyer2, "buyer.three@example.com", deskAdmin)...)
	got := m.smtp.Received()
	if !strings.Contains(got[0].Body, "Revision 2") || !strings.Contains(got[0].Body, "purchasing") ||
		!strings.Contains(got[0].Body, "https://desk.example.com/portal/") {
		t.Error(got[0].Body)
	}
	// A revision that changes no group tells nobody.
	l.Dir = definitions(t, revision("3"), replaceBuyer)
	if _, err := l.Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	m.want("nothing changed")
}
