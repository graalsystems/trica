package desk

// The hand-off of an external task to its provider (ADR 0074). Nothing leaves on its own:
// a signed-in person reads the text and sends it.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/graalsystems/trica/internal/desk/provider"
	"github.com/graalsystems/trica/internal/store"
)

// When an external task may leave for its provider.
const (
	SendOnClick  = "on_click"
	SendOnFiling = "on_filing"
)

// adapterManual is the adapter whose delivery is a person's.
const adapterManual = "manual"

// ErrHandoffChanged says the text is no longer the one the person read.
var ErrHandoffChanged = errors.New("handoff-changed")

// Handoff is what sending a task would do.
type Handoff struct {
	// Provider names it in the definitions.
	Provider string
	// Automatic says the desk delivers the request; otherwise the person pastes it at the
	// provider, then says it is sent.
	Automatic bool
	// NewTicketURL is where the person pastes it, when the definitions say.
	NewTicketURL string
	// Request is the exact text that leaves.
	Request provider.Request
}

// SendRequest is the click of a person.
type SendRequest struct {
	// Digest is that of the request the person read (Handoff.Request.Digest).
	Digest string
	// Reference is the one the provider gave, when a person already has it. It is left
	// empty when the desk delivers.
	Reference string
	// Attachments are the files the person ticked. A ticket holds none yet.
	Attachments []string
}

// handoff is an external task that somebody may act on, with what it takes to do so.
type handoff struct {
	ticket *Ticket
	task   TicketTask
	port   provider.Port
	Handoff
}

// port is the adapter of a provider: the one the server was given, else the manual one,
// which is what every provider falls back to.
func (e *Engine) port(name string, p Provider) provider.Port {
	if port := e.Ports[name]; port != nil && p.Adapter != adapterManual {
		return port
	}
	return provider.Manual{LinkTemplate: p.LinkTemplate, RefPattern: p.RefPattern}
}

// actsAsRequester says whether somebody acts for the requester of a ticket: the requester,
// or the filer while the requester is a future colleague who has no address.
func actsAsRequester(ticket *Ticket, email string) bool {
	requester := ticket.RequesterEmail
	if requester == "" {
		requester = ticket.FiledByEmail
	}
	return requester == email
}

// external finds an external task somebody may hand over, and draws its request. A task of
// send: on_click is its group's; one of send: on_filing is also the requester's and the
// filer's, who asked for it by filing.
func (e *Engine) external(ctx context.Context, t *Tx, ticketID, taskID, email string, admin bool) (*handoff, error) {
	ticket, err := t.seen(ctx, ticketID, email, admin)
	if err != nil {
		return nil, err
	}
	tasks, err := t.tasks(ctx, ticket.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(tasks, func(k TicketTask) bool { return k.ID == taskID })
	if i < 0 || tasks[i].Kind != TaskExternal {
		return nil, store.ErrNotFound
	}
	h := &handoff{ticket: ticket, task: tasks[i]}

	filed, err := e.definitionsAt(ctx, t.tx, ticket.DefinitionRevision)
	if err != nil {
		return nil, err
	}
	rt := filed.Bundle.requestType(ticket.TypeKey)
	if rt == nil {
		return nil, fmt.Errorf("desk: %s: revision %d has no type %s", ticket.Key, filed.Revision, ticket.TypeKey)
	}
	// The position of the task in its type, which is how it was created.
	if h.task.Seq > len(rt.Tasks) || rt.Tasks[h.task.Seq-1].Key != h.task.Key {
		return nil, fmt.Errorf("desk: %s: revision %d has no task %s", ticket.Key, filed.Revision, h.task.Key)
	}
	current, err := e.definitions(ctx, t.tx)
	if err != nil {
		return nil, err
	}
	allowed := current.Bundle.people(h.task.Group)[email]
	if rt.Tasks[h.task.Seq-1].Send == SendOnFiling {
		allowed = allowed || ticket.RequesterEmail == email || ticket.FiledByEmail == email
	}
	if !allowed {
		return nil, ErrNotAllowed
	}
	switch ticket.State {
	case StateOpen, StateInProgress, StateOnHold:
	default:
		return nil, fmt.Errorf("%w: a ticket in state %q hands nothing over", ErrTransition, ticket.State)
	}

	// Where and how is the provider's configuration now; what is said is what was filed.
	p, ok := current.Bundle.Providers[h.task.Provider]
	if !ok {
		p = filed.Bundle.Providers[h.task.Provider]
	}
	h.port = e.port(h.task.Provider, p)
	h.Provider, h.Automatic, h.NewTicketURL = h.task.Provider, h.port.Automatic(), p.NewTicketURL

	form, err := t.filedForm(ctx, ticket)
	if err != nil {
		return nil, err
	}
	content := provider.Handoff{
		Key: ticket.Key, Type: rt.Title["en"], Name: ticket.RequesterName, Email: ticket.RequesterEmail,
		Arrival: ticket.ArrivalDate, Entity: ticket.ArrivalEntity, Fields: filed.Bundle.shared(rt, form),
	}
	h.Request = provider.Request{
		Reference: ticket.Key + "/" + strconv.Itoa(h.task.Seq), Title: content.Type, Body: content.Text(),
	}
	return h, nil
}

// shared is the answers of a form that the type shares with providers, worded.
func (b *Bundle) shared(t *RequestType, form map[string]any) []provider.Slot {
	var out []provider.Slot
	for i := range t.Fields {
		f := &t.Fields[i]
		v, ok := form[f.Key]
		if !f.ShareWithProvider || !ok {
			continue
		}
		out = append(out, provider.Slot{Label: f.Label["en"], Value: b.worded(f, v)})
	}
	return out
}

// worded writes an answer as a person reads it.
func (b *Bundle) worded(f *Field, v any) string {
	name := func(key any) string {
		for _, o := range f.Options {
			if o.Key == key && o.Label["en"] != "" {
				return o.Label["en"]
			}
		}
		for _, it := range b.Catalogs[f.Catalog] {
			if it.Key == key && it.Label["en"] != "" {
				return it.Label["en"]
			}
		}
		return fmt.Sprint(key)
	}
	switch f.Kind {
	case "object":
		// Four values or the words, never the identifier of the object (ADR 0086).
		m, _ := v.(map[string]any)
		if text, _ := m["text"].(string); text != "" {
			return text
		}
		var said []string
		for _, k := range []string{"name", "model", "os", "serial"} {
			if s, _ := m[k].(string); s != "" {
				said = append(said, s)
			}
		}
		return strings.Join(said, ", ")
	case "choice":
		return name(v)
	case "multi_choice":
		keys, _ := v.([]any)
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = name(k)
		}
		return strings.Join(names, ", ")
	case "amount":
		if n, ok := integer(v); ok {
			return fmt.Sprintf("%d.%02d %s", n/100, n%100, f.Currency)
		}
	case "boolean":
		if v == true {
			return "yes"
		}
		return "no"
	}
	return fmt.Sprint(v)
}

// PreviewHandoff returns the exact text that sending a task would hand over, to whoever may
// send it. It writes nothing. A task already sent has what was sent in its HandoffText.
func (e *Engine) PreviewHandoff(ctx context.Context, ticketID, taskID string, by Viewer) (*Handoff, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(taskID) {
		return nil, store.ErrNotFound
	}
	var out *Handoff
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		h, err := e.external(ctx, t, ticketID, taskID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		if _, err := NextTaskState(h.task.State, WorkSend); err != nil {
			return err
		}
		out = &h.Handoff
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Send hands an external task to its provider, once: the click of a signed-in person who
// read the text. The task then waits for the provider. When the desk delivers, the request
// is queued in the outbox; otherwise the person has pasted it at the provider and may give
// the reference now or later.
func (e *Engine) Send(ctx context.Context, ticketID, taskID string, s SendRequest, by Viewer) (*Ticket, error) {
	if by.Principal == nil || !by.Principal.Interactive {
		return nil, ErrHumanOnly
	}
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(taskID) {
		return nil, store.ErrNotFound
	}
	if len(s.Attachments) > 0 {
		return nil, &InvalidForm{Errors: []FieldError{{Field: "attachments", Message: "the ticket has no such file"}}}
	}
	actor := by.Principal.Subject

	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		h, err := e.external(ctx, t, ticketID, taskID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		state, err := NextTaskState(h.task.State, WorkSend)
		if err != nil {
			return err
		}
		if s.Digest != h.Request.Digest() {
			return ErrHandoffChanged
		}
		var receipt provider.Receipt
		if s.Reference != "" {
			if h.Automatic {
				return &InvalidForm{Errors: []FieldError{{Field: "reference", Message: "the provider gives it when the desk delivers"}}}
			}
			if receipt, err = accept(h.port, s.Reference); err != nil {
				return err
			}
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_tasks SET state = $2, handed_at = now(), handoff_text = $3,
			external_ref = $4, external_url = $5 WHERE id = $1`,
			h.task.ID, state, h.Request.Body, nullable(receipt.Reference), nullable(receipt.URL)); err != nil {
			return err
		}
		event, err := t.AddEvent(ctx, Event{TicketID: h.ticket.ID, Actor: actor, Kind: "task." + state, Data: map[string]any{
			"task": h.task.ID, "key": h.task.Key, "provider": h.Provider, "text_length": len(h.Request.Body),
			"reference_pending": receipt.Reference == "",
		}})
		if err != nil {
			return err
		}
		if h.Automatic {
			if _, err := t.tx.Exec(ctx, `INSERT INTO desk_outbox (ticket_id, event_id, channel, template, dedupe_key, payload)
				VALUES ($1, $2, 'provider', 'handoff', $3, $4)`, h.ticket.ID, event, handoffKey(h.task.ID), map[string]any{
				"ticket": h.ticket.Key, "task": h.task.ID, "provider": h.Provider, "reference": h.Request.Reference,
			}); err != nil {
				return err
			}
		}
		if err := t.touch(ctx, h.ticket.ID); err != nil {
			return err
		}
		out, err = t.ticket(ctx, h.ticket.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetReference records the reference the provider gave for a task it holds, typed by a
// person who may send it, or corrects it. A delivery still queued is dropped: the request
// is there.
func (e *Engine) SetReference(ctx context.Context, ticketID, taskID, reference string, by Viewer) (*Ticket, error) {
	email, err := e.Store.identify(ctx, by.Principal)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(ticketID) || !uuidPattern.MatchString(taskID) {
		return nil, store.ErrNotFound
	}
	actor := by.Principal.Subject

	var out *Ticket
	err = e.Store.Write(ctx, func(t *Tx) error {
		out = nil
		h, err := e.external(ctx, t, ticketID, taskID, email, by.DeskAdmin)
		if err != nil {
			return err
		}
		if h.task.State != TaskWaitingExternal {
			return fmt.Errorf("%w: a task in state %q is not with its provider", ErrTransition, h.task.State)
		}
		receipt, err := accept(h.port, reference)
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE desk_tasks SET external_ref = $2, external_url = $3 WHERE id = $1`,
			h.task.ID, receipt.Reference, nullable(receipt.URL)); err != nil {
			return err
		}
		if err := t.dropDelivery(ctx, h.task.ID); err != nil {
			return err
		}
		if _, err := t.AddEvent(ctx, Event{TicketID: h.ticket.ID, Actor: actor, Kind: "task.referenced", Data: map[string]any{
			"task": h.task.ID, "key": h.task.Key, "provider": h.Provider,
		}}); err != nil {
			return err
		}
		if err := t.touch(ctx, h.ticket.ID); err != nil {
			return err
		}
		out, err = t.ticket(ctx, h.ticket.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func accept(port provider.Port, reference string) (provider.Receipt, error) {
	got, err := port.Accept(strings.TrimSpace(reference))
	if err != nil {
		return got, &InvalidForm{Errors: []FieldError{{Field: "reference", Message: "is not a reference of this provider"}}}
	}
	return got, nil
}

// handoffKey is the outbox's name for the delivery of a task: there is one.
func handoffKey(taskID string) string { return "handoff:" + taskID }

// dropDelivery gives up a delivery of a task that is still queued.
func (t *Tx) dropDelivery(ctx context.Context, taskID string) error {
	_, err := t.tx.Exec(ctx, `UPDATE desk_outbox SET state = 'dead' WHERE dedupe_key = $1 AND state IN ('pending', 'failed')`,
		handoffKey(taskID))
	return err
}
