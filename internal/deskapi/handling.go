package deskapi

// Handling and administration (ADR 0074).

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

func deskTaskView(t *desk.RequestType, k desk.TicketTask, allowed []string, words desk.Labels) api.DeskTask {
	label := api.DeskText{}
	// A task keeps the position its type gave it.
	if t != nil && k.Seq <= len(t.Tasks) {
		label = deskText(t.Tasks[k.Seq-1].Label)
	}
	return api.DeskTask{ID: k.ID, Key: k.Key, Label: label, Kind: k.Kind, Group: k.Group,
		GroupLabel: deskText(words.Group(k.Group)), Provider: k.Provider,
		State: k.State, ExternalRef: k.ExternalRef, ExternalURL: k.ExternalURL, HandoffText: k.HandoffText,
		ResultNote: k.ResultNote, OpenedAt: k.OpenedAt, HandedAt: k.HandedAt, DoneAt: k.DoneAt,
		Allowed: append([]string{}, allowed...)}
}

func (a *deskAPI) Work(ctx context.Context, by api.DeskCaller) ([]api.DeskWork, error) {
	v, err := viewer(by)
	if err != nil {
		return nil, err
	}
	got, err := a.engine.Queue(ctx, v)
	if err != nil {
		return nil, deskError(err)
	}
	out := []api.DeskWork{}
	for _, w := range got {
		out = append(out, api.DeskWork{Ticket: ticketSummary(w.Ticket, w.Labels),
			Task: deskTaskView(w.Type, w.Task, w.Actions, w.Labels)})
	}
	return out, nil
}

// named is the caller, and the identifier of the ticket they name.
func (a *deskAPI) named(ctx context.Context, by api.DeskCaller, ref string) (desk.Viewer, string, error) {
	v, err := viewer(by)
	if err != nil {
		return v, "", err
	}
	id, err := a.engine.Store.TicketID(ctx, ref)
	return v, id, deskError(err)
}

// changed runs a change of the ticket ref and returns the ticket as its caller reads it.
func (a *deskAPI) changed(ctx context.Context, by api.DeskCaller, ref string, change func(desk.Viewer, string) error) (api.DeskTicket, error) {
	v, id, err := a.named(ctx, by, ref)
	if err != nil {
		return api.DeskTicket{}, err
	}
	if err := change(v, id); err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	return a.view(ctx, by, v, id)
}

// human refuses a program before anything is read: it learns nothing of a ticket.
func human(by api.DeskCaller) error {
	v, err := viewer(by)
	if err != nil {
		return err
	}
	if !v.Principal.Interactive {
		return deskError(desk.ErrHumanOnly)
	}
	return nil
}

func (a *deskAPI) Handoff(ctx context.Context, by api.DeskCaller, ref, task string) (api.DeskHandoff, error) {
	v, id, err := a.named(ctx, by, ref)
	if err != nil {
		return api.DeskHandoff{}, err
	}
	h, err := a.engine.PreviewHandoff(ctx, id, task, v)
	if err != nil {
		return api.DeskHandoff{}, deskError(err)
	}
	return api.DeskHandoff{Provider: h.Provider, Automatic: h.Automatic, NewTicketURL: h.NewTicketURL,
		Reference: h.Request.Reference, Title: h.Request.Title, Body: h.Request.Body, Digest: h.Request.Digest()}, nil
}

func (a *deskAPI) Send(ctx context.Context, by api.DeskCaller, ref, task string, in api.DeskSend) (api.DeskTicket, error) {
	if err := human(by); err != nil {
		return api.DeskTicket{}, err
	}
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.Send(ctx, id, task, desk.SendRequest{Digest: in.Digest, Reference: in.Reference}, v)
		return err
	})
}

func (a *deskAPI) SetReference(ctx context.Context, by api.DeskCaller, ref, task string, in api.DeskReference) (api.DeskTicket, error) {
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.SetReference(ctx, id, task, in.Reference, v)
		return err
	})
}

func (a *deskAPI) Complete(ctx context.Context, by api.DeskCaller, ref, task string, in api.DeskCompletion) (api.DeskTicket, error) {
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.CompleteTask(ctx, id, task, in.Note, v)
		return err
	})
}

func (a *deskAPI) Reopen(ctx context.Context, by api.DeskCaller, ref string, in api.DeskTurn) (api.DeskTicket, error) {
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.Reopen(ctx, id, in.Comment, v)
		return err
	})
}

func (a *deskAPI) Resolve(ctx context.Context, by api.DeskCaller, ref string, in api.DeskTurn) (api.DeskTicket, error) {
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.Resolve(ctx, id, in.Comment, v)
		return err
	})
}

func (a *deskAPI) Reassign(ctx context.Context, by api.DeskCaller, ref, approval string, in api.DeskReassignment) (api.DeskTicket, error) {
	if err := human(by); err != nil {
		return api.DeskTicket{}, err
	}
	return a.changed(ctx, by, ref, func(v desk.Viewer, id string) error {
		_, err := a.engine.Reassign(ctx, id, approval, in.Group, in.Reason, v)
		return err
	})
}

// States of the definitions directory against what is in force.
const (
	directoryInForce = "in_force"
	directoryPending = "pending"
	directoryRefused = "refused"
	directoryUnset   = "unset"
)

func (a *deskAPI) Definitions(ctx context.Context, by api.DeskCaller) (api.DeskDefinitions, error) {
	out := api.DeskDefinitions{Directory: api.DeskDirectory{State: directoryUnset}}
	if _, err := viewer(by); err != nil {
		return out, err
	}
	active, err := a.engine.Store.Active(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		active = nil
	case err != nil:
		return out, err
	default:
		out.Active = activeDefinitions(active)
	}
	if a.admin.Loader != nil {
		out.Directory = directory(a.admin.Loader.Dir, active)
	}
	return out, nil
}

func activeDefinitions(d *desk.Definitions) *api.DeskActiveDefinitions {
	out := &api.DeskActiveDefinitions{Revision: d.Revision, Digest: d.Digest, ActivatedAt: d.ActivatedAt,
		Types: []api.DeskTypeName{}, Groups: []api.DeskGroupSize{}}
	for _, t := range d.Bundle.Types {
		out.Types = append(out.Types, api.DeskTypeName{Key: t.Key, Kind: t.Kind, Title: deskText(t.Title)})
	}
	names := make([]string, 0, len(d.Bundle.Groups))
	for name := range d.Bundle.Groups {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		g := d.Bundle.Groups[name]
		out.Groups = append(out.Groups, api.DeskGroupSize{Name: name, People: len(g.Members), Sources: len(g.Sources)})
	}
	return out
}

// directory says what a reload would do with the directory, by the loader's own rules.
func directory(dir string, active *desk.Definitions) api.DeskDirectory {
	revision, digest, err := desk.Inspect(dir)
	var refused *desk.Refusal
	switch {
	case errors.As(err, &refused):
		return api.DeskDirectory{State: directoryRefused, Reason: refused.Reason, Detail: refused.Err.Error()}
	case err != nil:
		return api.DeskDirectory{State: directoryRefused, Reason: desk.RefusedInvalid, Detail: err.Error()}
	}
	out := api.DeskDirectory{State: directoryPending, Revision: revision}
	if active == nil {
		return out
	}
	if err := desk.Supersedes(revision, digest, active.Revision, active.Digest); errors.As(err, &refused) {
		out.State, out.Reason, out.Detail = directoryRefused, refused.Reason, refused.Err.Error()
	} else if revision == active.Revision {
		out.State = directoryInForce
	}
	return out
}

func (a *deskAPI) Reload(ctx context.Context, by api.DeskCaller) (api.DeskReload, error) {
	out := api.DeskReload{GroupsChanged: []string{}}
	if err := human(by); err != nil {
		return out, err
	}
	v, err := viewer(by)
	if err != nil {
		return out, err
	}
	if a.admin.Loader == nil {
		return out, &api.DeskError{Status: http.StatusConflict, Slug: "no-definitions-directory",
			Detail: "this server has no definitions directory to read"}
	}
	done, err := a.admin.Loader.Load(ctx, v.Principal.Subject)
	var refused *desk.Refusal
	if errors.As(err, &refused) {
		if a.admin.Reloaded != nil {
			a.admin.Reloaded(0, refused)
		}
		return out, &api.DeskError{Status: http.StatusUnprocessableEntity, Slug: "definitions-refused",
			Detail: refused.Reason + ": " + refused.Err.Error()}
	}
	if err != nil {
		return out, deskError(err)
	}
	active, err := a.engine.Store.Active(ctx)
	if err != nil {
		return out, deskError(err)
	}
	out.Revision, out.PreviousRevision = active.Revision, active.Revision
	if done != nil {
		out.Activated, out.PreviousRevision = true, done.PreviousRevision
		for _, g := range done.Groups {
			out.GroupsChanged = append(out.GroupsChanged, g.Name)
		}
	}
	if a.admin.Reloaded != nil {
		a.admin.Reloaded(active.Revision, nil)
	}
	return out, nil
}

func (a *deskAPI) Identities(ctx context.Context, by api.DeskCaller) ([]api.DeskIdentity, error) {
	if _, err := viewer(by); err != nil {
		return nil, err
	}
	got, err := a.engine.Store.Conflicts(ctx)
	if err != nil {
		return nil, deskError(err)
	}
	out := []api.DeskIdentity{}
	for _, i := range got {
		out = append(out, api.DeskIdentity{Subject: i.Subject, Email: i.Email, Name: i.Name, FirstSeen: i.FirstSeen,
			LastSeen: i.LastSeen, HeldBy: i.HeldBy})
	}
	return out, nil
}

func (a *deskAPI) ConfirmIdentity(ctx context.Context, by api.DeskCaller, in api.DeskIdentityConfirmation) error {
	v, err := viewer(by)
	if err != nil {
		return err
	}
	return deskError(a.engine.ConfirmIdentity(ctx, in.Subject, in.Email, v))
}
