package desk

// The outbox of the desk (ADR 0082). What has to be told is queued in the transaction of
// the event it tells about, so that neither is ever without the other; the worker then
// works out who is to know, one row for each, and delivers with retries. A row holds
// identifiers and, until it is delivered, an address: never the text of a ticket.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/desk/notify"
)

// OutboxChannel is the notification channel that wakes the worker.
const OutboxChannel = "trica_desk"

const (
	channelEmail = "email"
	// intent is the template of a row that says what happened and not yet to whom.
	intent = "intent"

	// maxAttempts is after how many failures a delivery is given up.
	maxAttempts = 8
	// claimed is how long a row a worker took is left to it.
	claimed = 10 * time.Minute
	// batch bounds the rows of one pass, so that timers get their turn.
	batch = 200
)

// backoff is the wait after a failed attempt: 1 minute, then four times longer, 6 hours at most.
func backoff(attempts int) time.Duration {
	d := time.Minute
	for i := 1; i < attempts && d < 6*time.Hour; i++ {
		d *= 4
	}
	return min(d, 6*time.Hour)
}

// Events of which people are told.
var mailed = map[string]bool{
	"approval.requested": true, "approval.moved": true, "approval.unblocked": true, "approval.blocked": true,
	"approval.reminded": true, "task.open": true, "task.reminded": true,
	"ticket.resolved": true, "ticket.rejected": true,
}

// announce queues, in the transaction of an event, what is to be told about it.
func (t *Tx) announce(ctx context.Context, e Event, id int64) error {
	if err := t.announcePhase(ctx, e, id); err != nil {
		return err
	}
	if !mailed[e.Kind] {
		return nil
	}
	payload := map[string]any{"event": e.Kind}
	for _, k := range []string{"approval", "task", "group"} {
		if v, ok := e.Data[k]; ok {
			payload[k] = v
		}
	}
	dedupe := "event:" + strconv.FormatInt(id, 10) + ":" + channelEmail
	if e.Kind == "task.open" {
		// The tasks of one group open together: one mail.
		dedupe = fmt.Sprintf("tasks:%s:%v:%s", e.TicketID, e.Data["group"], channelEmail)
	}
	return t.queue(ctx, e.TicketID, id, channelEmail, dedupe, payload)
}

// queue writes an intent and wakes the worker when the transaction commits.
func (t *Tx) queue(ctx context.Context, ticketID string, event int64, channel, dedupe string, payload map[string]any) error {
	var ev any
	if event != 0 {
		ev = event
	}
	if _, err := t.tx.Exec(ctx, `INSERT INTO desk_outbox (ticket_id, event_id, channel, template, dedupe_key, payload)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (dedupe_key) DO NOTHING`,
		nullable(ticketID), ev, channel, intent, dedupe, payload); err != nil {
		return fmt.Errorf("desk: outbox: %w", err)
	}
	_, err := t.tx.Exec(ctx, `SELECT pg_notify($1, '')`, OutboxChannel)
	return err
}

// Activated is what Loader.OnActivate is for on a server that sends: the lines are
// reassessed, and who approves is told that the approval groups changed.
func (e *Engine) Activated(ctx context.Context, t *Tx, a Activation) error {
	if err := e.Reassess(ctx, t, a); err != nil {
		return err
	}
	if len(a.Groups) == 0 {
		return nil
	}
	return t.queue(ctx, "", 0, channelEmail, "activation:"+strconv.Itoa(a.Revision),
		map[string]any{"event": "definitions.activated", "revision": a.Revision, "previous": a.PreviousRevision})
}

// Worker does what the desk does on its own: its timers, and the delivery of its outbox.
// One replica at a time runs it.
type Worker struct {
	Engine *Engine
	// Mail delivers the mails; nil sends none.
	Mail notify.Sender
	// Webhooks are the destinations told about the phases of tickets.
	Webhooks []*notify.Poster
	Locales  []string
	Admins   []string
	// PublicURL is the address of the portal, which links are built from.
	PublicURL string
	Log       *slog.Logger
	// Observe, when set, counts what became of a delivery: sent, retried or dead.
	Observe func(channel, result string)
}

// Pass runs the timers that are due, then delivers what is waiting.
func (w *Worker) Pass(ctx context.Context) error {
	err := w.Engine.Tick(ctx)
	return errors.Join(err, w.deliver(ctx))
}

type row struct {
	id       int64
	ticket   string
	channel  string
	template string
	to       string
	dedupe   string
	payload  payload
	attempts int
}

type payload struct {
	Event    string `json:"event,omitempty"`
	Approval string `json:"approval,omitempty"`
	Task     string `json:"task,omitempty"`
	Group    string `json:"group,omitempty"`
	Revision int    `json:"revision,omitempty"`
	Previous int    `json:"previous,omitempty"`
	// Of a webhook: the ticket as the event left it.
	Phase   string `json:"phase,omitempty"`
	Key     string `json:"key,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Type    string `json:"type,omitempty"`
	State   string `json:"state,omitempty"`
	Version int    `json:"version,omitempty"`
	At      string `json:"at,omitempty"`
	// Destination of a webhook; Status what one answered.
	Destination string `json:"destination,omitempty"`
	Status      int    `json:"status,omitempty"`
}

// claim takes the next due row, leaving it to this worker for a while.
func (w *Worker) claim(ctx context.Context) (*row, error) {
	var r row
	err := w.Engine.Store.DB.Pool.QueryRow(ctx, `
		UPDATE desk_outbox SET attempts = attempts + 1, next_attempt_at = now() + make_interval(secs => $2)
		WHERE id = (SELECT id FROM desk_outbox WHERE state = 'pending' AND channel = ANY($1) AND next_attempt_at <= now()
			ORDER BY next_attempt_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, coalesce(ticket_id::text, ''), channel, template, coalesce(recipient, ''), dedupe_key, payload, attempts`,
		[]string{channelEmail, channelWebhook}, claimed.Seconds()).
		Scan(&r.id, &r.ticket, &r.channel, &r.template, &r.to, &r.dedupe, &r.payload, &r.attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("desk: outbox: %w", err)
	}
	return &r, nil
}

func (w *Worker) deliver(ctx context.Context) error {
	var errs []error
	for range batch {
		if ctx.Err() != nil {
			break
		}
		r, err := w.claim(ctx)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if r == nil {
			break
		}
		if r.template == intent {
			// A failure leaves the row to a later pass.
			if err := w.expand(ctx, r); err != nil {
				errs = append(errs, fmt.Errorf("desk: outbox row %d: %w", r.id, err))
			}
			continue
		}
		var failure error
		if r.channel == channelWebhook {
			failure = w.post(ctx, r)
			if err := w.refused(ctx, r, failure); err != nil {
				errs = append(errs, err)
			}
		} else {
			failure = w.send(ctx, r)
		}
		if err := w.done(ctx, r, failure); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// done records what became of a delivery. The address goes once it is no longer needed.
func (w *Worker) done(ctx context.Context, r *row, failure error) error {
	if ctx.Err() != nil {
		return nil // stopping: the claim runs out and the row is taken again
	}
	pool := w.Engine.Store.DB.Pool
	result := "sent"
	var err error
	switch {
	case failure == nil:
		_, err = pool.Exec(ctx, `UPDATE desk_outbox SET state = 'sent', sent_at = now(), recipient = NULL, last_error = NULL
			WHERE id = $1`, r.id)
	case r.attempts >= maxAttempts || errors.Is(failure, errNoDestination):
		result = "dead"
		_, err = pool.Exec(ctx, `UPDATE desk_outbox SET state = 'dead', recipient = NULL, last_error = $2 WHERE id = $1`,
			r.id, failure.Error())
	default:
		result = "retried"
		_, err = pool.Exec(ctx, `UPDATE desk_outbox SET next_attempt_at = now() + make_interval(secs => $2), last_error = $3
			WHERE id = $1`, r.id, backoff(r.attempts).Seconds(), failure.Error())
	}
	if failure != nil && w.Log != nil {
		w.Log.Warn("desk: not delivered", "outbox_id", r.id, "channel", r.channel, "template", r.template,
			"attempt", r.attempts, "result", result, "error", failure.Error())
	}
	if w.Observe != nil {
		w.Observe(r.channel, result)
	}
	return err
}

// send delivers one row. Its error names no address and quotes nothing.
func (w *Worker) send(ctx context.Context, r *row) error {
	if w.Mail == nil {
		return errors.New("no mail server is configured")
	}
	data := notify.Data{Revision: r.payload.Revision, Destination: r.payload.Destination, Status: r.payload.Status,
		Link: strings.TrimRight(w.PublicURL, "/") + "/portal/"}
	var types map[string]string
	if r.ticket != "" {
		ticket, err := w.Engine.Store.Ticket(ctx, r.ticket)
		if err != nil {
			return errors.New("the ticket cannot be read")
		}
		d, err := w.Engine.definitionsAt(ctx, w.Engine.Store.DB.Pool, ticket.DefinitionRevision)
		if err != nil {
			return errors.New("the definitions of the ticket cannot be read")
		}
		data.Key = ticket.Key
		data.Link += "tickets/" + ticket.Key
		types = map[string]string{"en": ticket.TypeKey}
		if rt := d.Bundle.requestType(ticket.TypeKey); rt != nil {
			types = rt.Title
		}
	} else {
		groups, _, err := w.changedApprovers(ctx, r.payload)
		if err != nil {
			return errors.New("the definitions cannot be read")
		}
		data.Groups = groups
	}
	subject, body, err := notify.Compose(w.Locales, r.template, data, types)
	if err != nil {
		return errors.New("the mail cannot be worded")
	}
	return w.Mail.Send(ctx, notify.Message{ID: strconv.FormatInt(r.id, 10), To: r.to, Subject: subject, Body: body})
}

// expand turns an intent into one row for each person who is to know, as things stand now.
func (w *Worker) expand(ctx context.Context, r *row) error {
	if r.channel == channelWebhook {
		return w.expandWebhook(ctx, r)
	}
	var template string
	var people []string
	if w.Mail != nil {
		var err error
		if template, people, err = w.audience(ctx, r); err != nil {
			return err
		}
	}
	slices.Sort(people)
	people = slices.Compact(people)
	return w.Engine.Store.Write(ctx, func(t *Tx) error {
		for i, to := range people {
			if to == "" {
				continue
			}
			if _, err := t.tx.Exec(ctx, `INSERT INTO desk_outbox (ticket_id, channel, template, recipient, dedupe_key, payload)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (dedupe_key) DO NOTHING`,
				nullable(r.ticket), r.channel, template, to, r.dedupe+":"+strconv.Itoa(i), r.payload); err != nil {
				return err
			}
		}
		_, err := t.tx.Exec(ctx, `UPDATE desk_outbox SET state = 'sent', sent_at = now() WHERE id = $1`, r.id)
		return err
	})
}

// expandWebhook turns an intent into one row for each destination that wants it.
func (w *Worker) expandWebhook(ctx context.Context, r *row) error {
	return w.Engine.Store.Write(ctx, func(t *Tx) error {
		for _, name := range w.destinations(r.payload) {
			p := r.payload
			p.Destination = name
			if _, err := t.tx.Exec(ctx, `INSERT INTO desk_outbox (ticket_id, channel, template, dedupe_key, payload)
				VALUES ($1, $2, $3, $4, $5) ON CONFLICT (dedupe_key) DO NOTHING`,
				nullable(r.ticket), r.channel, webhookMessage, r.dedupe+":"+name, p); err != nil {
				return err
			}
		}
		_, err := t.tx.Exec(ctx, `UPDATE desk_outbox SET state = 'sent', sent_at = now() WHERE id = $1`, r.id)
		return err
	})
}

// audience says which mail an intent is and who gets it.
func (w *Worker) audience(ctx context.Context, r *row) (string, []string, error) {
	s := w.Engine.Store
	if r.payload.Event == "definitions.activated" {
		groups, people, err := w.changedApprovers(ctx, r.payload)
		if err != nil || len(groups) == 0 {
			return "", nil, err
		}
		return notify.DefinitionsActivated, append(people, w.Admins...), nil
	}
	ticket, err := s.Ticket(ctx, r.ticket)
	if err != nil {
		return "", nil, err
	}
	d, err := w.Engine.definitions(ctx, s.DB.Pool)
	if err != nil {
		return "", nil, err
	}
	switch r.payload.Event {
	case "webhook.refused":
		return notify.WebhookRefused, slices.Clone(w.Admins), nil
	case "approval.blocked":
		return notify.ApprovalBlocked, slices.Clone(w.Admins), nil
	case "approval.requested", "approval.moved", "approval.unblocked", "approval.reminded":
		template := notify.ApprovalRequested
		if r.payload.Event == "approval.reminded" {
			template = notify.ApprovalReminder
		}
		lines, err := s.Approvals(ctx, ticket.ID)
		if err != nil {
			return "", nil, err
		}
		i := slices.IndexFunc(lines, func(l ApprovalLine) bool { return l.ID == r.payload.Approval })
		if i < 0 || lines[i].State != ApprovalRequested || lines[i].Holder == "" {
			return "", nil, nil // decided or cancelled in the meantime
		}
		excluded := excludedFrom(ticket, lines)
		var people []string
		for p := range d.Bundle.people(lines[i].Holder) {
			if !excluded[p] {
				people = append(people, p)
			}
		}
		return template, people, nil
	case "task.open", "task.reminded":
		template := notify.TaskOpen
		if r.payload.Event == "task.reminded" {
			template = notify.TaskReminder
		}
		tasks, err := s.Tasks(ctx, ticket.ID)
		if err != nil {
			return "", nil, err
		}
		if !slices.ContainsFunc(tasks, func(k TicketTask) bool {
			if r.payload.Task != "" && r.payload.Event == "task.reminded" && k.ID != r.payload.Task {
				return false
			}
			return k.Group == r.payload.Group && (k.State == TaskOpen || k.State == TaskWaitingExternal)
		}) {
			return "", nil, nil // done in the meantime
		}
		return template, slices.Collect(maps.Keys(d.Bundle.people(r.payload.Group))), nil
	case "ticket.resolved", "ticket.rejected":
		template := notify.TicketResolved
		if r.payload.Event == "ticket.rejected" {
			template = notify.TicketRejected
		}
		// A future colleague has no address yet: who filed for them is told.
		to := ticket.RequesterEmail
		if to == "" {
			to = ticket.FiledByEmail
		}
		return template, []string{to}, nil
	}
	return "", nil, nil
}

// changedApprovers returns the approval and fallback groups whose members an activation
// changed, with everybody who was or is in one.
func (w *Worker) changedApprovers(ctx context.Context, p payload) ([]string, []string, error) {
	var bundles []*Bundle
	for _, revision := range []int{p.Previous, p.Revision} {
		if revision == 0 {
			bundles = append(bundles, &Bundle{})
			continue
		}
		d, err := w.Engine.definitionsAt(ctx, w.Engine.Store.DB.Pool, revision)
		if err != nil {
			return nil, nil, err
		}
		bundles = append(bundles, d.Bundle)
	}
	before, after := bundles[0], bundles[1]
	approving := map[string]bool{}
	for _, b := range bundles {
		for _, t := range b.Types {
			for _, a := range t.Approvals {
				for _, g := range append([]string{a.Group}, a.Fallback...) {
					approving[g] = true
				}
			}
		}
	}
	var groups, people []string
	for _, g := range slices.Sorted(maps.Keys(approving)) {
		was, is := before.people(g), after.people(g)
		if maps.Equal(was, is) {
			continue
		}
		groups = append(groups, g)
		people = append(people, slices.Collect(maps.Keys(was))...)
		people = append(people, slices.Collect(maps.Keys(is))...)
	}
	return groups, people, nil
}

// Backlog is how many deliveries wait, and since when the oldest does.
func (s *Store) Backlog(ctx context.Context) (pending, blocked int, oldest time.Duration, err error) {
	var seconds float64
	err = s.DB.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM desk_outbox WHERE state = 'pending' AND channel <> 'provider'),
		(SELECT count(*) FROM desk_approvals WHERE state = 'requested' AND blocked),
		(SELECT coalesce(extract(epoch FROM now() - min(created_at)), 0)::float8 FROM desk_outbox
			WHERE state = 'pending' AND channel <> 'provider')`).Scan(&pending, &blocked, &seconds)
	return pending, blocked, time.Duration(seconds * float64(time.Second)), err
}
