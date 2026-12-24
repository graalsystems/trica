package desk

// The webhooks of the desk (ADR 0082): other systems are told that a ticket reached a
// phase, with identifiers only, so that they read the ticket under their own rights.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/desk/notify"
)

const (
	channelWebhook = "webhook"
	// webhookMessage is the template of a delivery to one destination.
	webhookMessage = "event"
)

// phaseOf is the phase of a ticket an event announces to other systems, "" for none.
func phaseOf(e Event) string {
	from, _ := e.Data["from"].(string)
	switch e.Kind {
	case "ticket.created":
		return "created"
	case "ticket." + StateOpen:
		if from == StateAwaitingApproval {
			return "approved"
		}
	case "ticket." + StateInProgress:
		if from == StateResolved {
			return "reopened"
		}
	case "ticket." + StateResolved, "ticket." + StateRejected, "ticket." + StateCancelled, "ticket." + StateClosed:
		return strings.TrimPrefix(e.Kind, "ticket.")
	}
	return ""
}

// announcePhase queues the webhooks of an event, with the ticket as the event left it.
func (t *Tx) announcePhase(ctx context.Context, e Event, id int64) error {
	phase := phaseOf(e)
	if phase == "" {
		return nil
	}
	ticket, err := t.ticket(ctx, e.TicketID)
	if err != nil {
		return err
	}
	return t.queue(ctx, e.TicketID, id, channelWebhook, "event:"+strconv.FormatInt(id, 10)+":"+channelWebhook,
		map[string]any{"phase": phase, "key": ticket.Key, "kind": ticket.Kind, "type": ticket.TypeKey,
			"state": ticket.State, "version": ticket.Version, "at": time.Now().UTC().Format(time.RFC3339)})
}

// webhookBody is what a receiver gets.
type webhookBody struct {
	ID         string        `json:"id"`
	OccurredAt string        `json:"occurred_at"`
	Event      string        `json:"event"`
	Phase      string        `json:"phase"`
	RunKey     string        `json:"run_key"`
	Ticket     webhookTicket `json:"ticket"`
}

type webhookTicket struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	Type    string `json:"type"`
	State   string `json:"state"`
	Version int    `json:"version"`
	URL     string `json:"url"`
}

// destinations returns the names of those who are told about an intent.
func (w *Worker) destinations(p payload) []string {
	var out []string
	for _, h := range w.Webhooks {
		if h.Hook().Wants(p.Phase, p.Kind, p.Type) {
			out = append(out, h.Hook().Name)
		}
	}
	return out
}

var errNoDestination = errors.New("the destination is not configured any more")

// post delivers one row to its destination. A retry sends the same bytes under the same
// Idempotency-Key.
func (w *Worker) post(ctx context.Context, r *row) error {
	i := slices.IndexFunc(w.Webhooks, func(p *notify.Poster) bool { return p.Hook().Name == r.payload.Destination })
	if i < 0 {
		return errNoDestination
	}
	p := r.payload
	id := strconv.FormatInt(r.id, 10)
	body, err := json.Marshal(webhookBody{
		ID: id, OccurredAt: p.At, Event: "ticket." + p.Phase, Phase: p.Phase, RunKey: p.Key + ":" + p.Phase,
		Ticket: webhookTicket{Key: p.Key, Kind: p.Kind, Type: p.Type, State: p.State, Version: p.Version,
			URL: strings.TrimRight(w.PublicURL, "/") + "/portal/tickets/" + p.Key},
	})
	if err != nil {
		return err
	}
	return w.Webhooks[i].Post(ctx, id, body)
}

// refused tells the administrators, once a day and destination, that a receiver will not
// take what it is sent.
func (w *Worker) refused(ctx context.Context, r *row, failure error) error {
	var status *notify.StatusError
	if !errors.As(failure, &status) || !status.Refused() {
		return nil
	}
	dedupe := "webhook-refused:" + r.payload.Destination + ":" + strconv.Itoa(status.Code) + ":" + time.Now().UTC().Format(time.DateOnly)
	return w.Engine.Store.Write(ctx, func(t *Tx) error {
		return t.queue(ctx, r.ticket, 0, channelEmail, dedupe, map[string]any{
			"event": "webhook.refused", "destination": r.payload.Destination, "status": status.Code,
		})
	})
}
