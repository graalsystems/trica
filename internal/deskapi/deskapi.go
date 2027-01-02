// Package deskapi serves internal/desk to the REST API (api.Desk, ADR 0025): the types
// of one become those of the other, and each refusal of the desk its problem.
package deskapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
)

type deskAPI struct {
	engine *desk.Engine
	// via is how the tickets filed here reach the desk: desk.ViaPortal on the portal
	// listener, desk.ViaAPI on the main one.
	via   string
	admin Admin
}

// Admin is what administering the desk needs; its zero value is a server that has no
// definitions directory.
type Admin struct {
	// Loader activates the definitions of the directory, as at start.
	Loader *desk.Loader
	// Reloaded, when set, is told the outcome of a reload, for the metrics.
	Reloaded func(revision int, refused *desk.Refusal)
}

var _ api.Desk = (*deskAPI)(nil)

// New serves e to the REST API; via is desk.ViaAPI or desk.ViaPortal.
func New(e *desk.Engine, via string, admin Admin) api.Desk {
	return &deskAPI{engine: e, via: via, admin: admin}
}

// viewer is the caller as the desk knows them. A token exchanged for a person has that
// person's rights on the desk's assistant endpoint, not here.
func viewer(by api.DeskCaller) (desk.Viewer, error) {
	p, ok := by.Principal.Credential.(*auth.Principal)
	if !ok || p == nil || p.Delegated {
		return desk.Viewer{}, deskError(desk.ErrHumanOnly)
	}
	return desk.Viewer{Principal: p, DeskAdmin: by.Admin}, nil
}

// deskRefusals are the errors of the desk that are a caller's, in the order they are
// matched: the slug of each problem is the text of its error.
var deskRefusals = []struct {
	err    error
	status int
}{
	{desk.ErrHumanOnly, http.StatusForbidden},
	{desk.ErrIdentityIncomplete, http.StatusForbidden},
	{desk.ErrIdentityConflict, http.StatusForbidden},
	{desk.ErrNotAllowed, http.StatusForbidden},
	{desk.ErrNotEligible, http.StatusForbidden},
	{desk.ErrAlreadyDecided, http.StatusConflict},
	{desk.ErrNotRequested, http.StatusConflict},
	{desk.ErrStaleVersion, http.StatusConflict},
	{desk.ErrTransition, http.StatusConflict},
	{desk.ErrHandoffChanged, http.StatusConflict},
	{desk.ErrNoDefinitions, http.StatusConflict},
	{desk.ErrReopenClosed, http.StatusConflict},
	{desk.ErrTasksPending, http.StatusConflict},
	{desk.ErrAttachmentTooLarge, http.StatusRequestEntityTooLarge},
	{desk.ErrAttachmentType, http.StatusUnsupportedMediaType},
	{desk.ErrAttachmentTicketFull, http.StatusUnprocessableEntity},
	{desk.ErrAttachmentClosed, http.StatusConflict},
	{desk.ErrDecisionChanged, http.StatusConflict},
	{desk.ErrNoApprovalRoute, http.StatusUnprocessableEntity},
	{desk.ErrUnknownType, http.StatusUnprocessableEntity},
}

var deskDetails = map[error]string{
	desk.ErrHumanOnly:          "only a signed-in person may do this",
	desk.ErrIdentityIncomplete: "your token carries no verified e-mail address, which is how the desk knows you",
	desk.ErrIdentityConflict:   "your e-mail address is held by another account; a desk administrator has to confirm yours",
	desk.ErrNotEligible:        "you are not who may decide this line",
	desk.ErrAlreadyDecided:     "the line is already decided or cancelled",
	desk.ErrNotRequested:       "the stage of this line is not reached yet",
	desk.ErrStaleVersion:       "the ticket changed; read it again",
	desk.ErrHandoffChanged:     "the text is not the one you read; read it again",
	desk.ErrNoDefinitions:      "no definitions are in force: nothing can be filed",
	desk.ErrNoApprovalRoute:    "no approval line applies to these answers",
	desk.ErrUnknownType:        "there is no such request type",
	desk.ErrReopenClosed:       "a ticket is reopened within 7 days of its resolution; file a new one",
	desk.ErrTasksPending:       "the ticket has tasks that are not finished",

	desk.ErrAttachmentTooLarge:   "a file is at most 10 MiB",
	desk.ErrAttachmentType:       "only a PDF, a PNG, a JPEG or a plain text file, whatever its name says, is accepted",
	desk.ErrAttachmentTicketFull: "the files of a ticket hold at most 25 MiB together",
	desk.ErrAttachmentClosed:     "a ticket that is over takes no new file",
	desk.ErrDecisionChanged:      "the ticket changed since you read it, a file was added; read it again",
}

// deskError words an error of the desk for the API. Others are passed on: the API knows
// "not found", and answers the rest as its own failure without their text.
func deskError(err error) error {
	var bad *desk.InvalidForm
	var quota *desk.QuotaError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &bad):
		out := &api.DeskError{Status: http.StatusUnprocessableEntity, Slug: "invalid-form", Detail: "the submission is not accepted"}
		for _, f := range bad.Errors {
			out.Fields = append(out.Fields, api.ProblemField{Field: f.Field, Message: f.Message})
		}
		return out
	case errors.As(err, &quota):
		secs := int(math.Ceil(quota.RetryAfter.Seconds()))
		return &api.DeskError{Status: http.StatusTooManyRequests, Slug: desk.ErrAttachmentQuota.Error(),
			Detail: "you uploaded your daily quota of bytes; try again later", RetryAfter: max(secs, 1)}
	case errors.Is(err, desk.ErrIdempotencyReuse):
		return &api.DeskError{Status: http.StatusConflict, Slug: "idempotency-reuse", Detail: desk.ErrIdempotencyReuse.Error()}
	}
	for _, r := range deskRefusals {
		if !errors.Is(err, r.err) {
			continue
		}
		detail := deskDetails[r.err]
		// What the engine adds after the name of its error is worded for the caller.
		if _, more, ok := strings.Cut(err.Error(), r.err.Error()+": "); ok {
			detail = more
		}
		if detail == "" {
			detail = "the desk refuses this"
		}
		return &api.DeskError{Status: r.status, Slug: r.err.Error(), Detail: detail}
	}
	return err
}

func (a *deskAPI) Membership(ctx context.Context, by api.DeskCaller) (*api.DeskMembership, error) {
	v, err := viewer(by)
	if err != nil || v.Principal.Kind != auth.KindUser || v.Principal.Email == "" {
		return nil, nil
	}
	groups, err := a.engine.Membership(ctx, v.Principal)
	switch {
	case errors.Is(err, desk.ErrIdentityConflict):
		return &api.DeskMembership{Groups: []string{}, IdentityConflict: true}, nil
	case err != nil:
		return nil, err
	}
	return &api.DeskMembership{Groups: append([]string{}, groups...)}, nil
}

func (a *deskAPI) Types(ctx context.Context, by api.DeskCaller) (api.DeskCatalogue, error) {
	out := api.DeskCatalogue{Types: []api.DeskTypeRef{}, Categories: []api.DeskCategory{}}
	v, err := viewer(by)
	if err != nil {
		return out, err
	}
	l, err := a.engine.Listing(ctx, v.Principal)
	if err != nil {
		return out, deskError(err)
	}
	out.Revision = l.Revision
	for _, o := range l.Types {
		out.Types = append(out.Types, typeRef(o))
	}
	for _, k := range l.Categories {
		out.Categories = append(out.Categories, api.DeskCategory{Key: k.Key, Title: deskText(k.Title),
			Description: deskText(k.Description), Icon: k.Icon})
	}
	return out, nil
}

func (a *deskAPI) Type(ctx context.Context, by api.DeskCaller, key string) (api.DeskType, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskType{}, err
	}
	revision, o, err := a.engine.Describe(ctx, key, v.Principal)
	if err != nil {
		return api.DeskType{}, deskError(err)
	}
	out := api.DeskType{DeskTypeRef: typeRef(*o), Revision: revision, AmountFrom: o.Type.AmountFrom, Fields: []api.DeskField{}}
	for _, f := range o.Type.Fields {
		out.Fields = append(out.Fields, api.DeskField{
			Key: f.Key, Kind: f.Kind, Label: deskText(f.Label), Help: deskText(f.Help), Required: f.Required,
			Choices: deskChoices(o.Choices[f.Key]), ShareWithProvider: f.ShareWithProvider, MaxLength: f.MaxLength,
			Currency: f.Currency, MinFiles: f.MinFiles, MaxFiles: maxFiles(f),
		})
	}
	return out, nil
}

func typeRef(o desk.Offered) api.DeskTypeRef {
	keywords := api.DeskKeywords{}
	for lang, words := range o.Type.Keywords {
		keywords[lang] = append([]string{}, words...)
	}
	return api.DeskTypeRef{Key: o.Type.Key, Kind: o.Type.Kind, Title: deskText(o.Type.Title),
		Description: deskText(o.Type.Description), Category: o.Type.Category, Keywords: keywords, General: o.Type.General,
		MayFile: o.MayFile, MayFileForOthers: o.MayFileForOthers}
}

func deskText(t desk.Text) api.DeskText {
	out := api.DeskText{}
	for k, v := range t {
		out[k] = v
	}
	return out
}

func deskChoices(cs []desk.Choice) []api.DeskChoice {
	out := []api.DeskChoice{}
	for _, c := range cs {
		out = append(out, api.DeskChoice{Key: c.Key, Label: deskText(c.Label), PriceCents: c.PriceCents, Currency: c.Currency})
	}
	return out
}

// maxFiles is the count a file field takes, nothing for another field.
func maxFiles(f desk.Field) int {
	if f.Kind != "file" {
		return 0
	}
	return f.MaxFileCount()
}

func (a *deskAPI) submission(in api.DeskFiling) desk.Submission {
	s := desk.Submission{Type: in.Type, Answers: in.Answers, Via: a.via, IdempotencyKey: in.IdempotencyKey}
	if f := in.For; f != nil {
		s.For = &desk.Beneficiary{Email: f.Email, Name: f.Name, ArrivalDate: f.ArrivalDate, Entity: f.Entity}
	}
	return s
}

func (a *deskAPI) Preview(ctx context.Context, by api.DeskCaller, in api.DeskFiling) (api.DeskPreview, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskPreview{}, err
	}
	got, err := a.engine.Preview(ctx, a.submission(in), v.Principal)
	if err != nil {
		return api.DeskPreview{}, deskError(err)
	}
	out := api.DeskPreview{Type: got.Type, Title: got.Title, TitleText: deskText(got.Labels.Title), Revision: got.DefinitionRevision, State: got.State,
		AmountCents: got.AmountCents, Currency: got.Currency, Approvals: []api.DeskPlanLine{}}
	for _, l := range got.Approvals {
		out.Approvals = append(out.Approvals, api.DeskPlanLine{Stage: l.Stage, Group: l.Group,
			GroupLabel: deskText(got.Labels.Group(l.Group)), Holder: l.Holder, HolderLabel: deskText(got.Labels.Group(l.Holder)),
			Blocked: l.Blocked})
	}
	return out, nil
}

func (a *deskAPI) File(ctx context.Context, by api.DeskCaller, in api.DeskFiling) (api.DeskTicket, bool, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskTicket{}, false, err
	}
	got, created, err := a.engine.File(ctx, a.submission(in), v.Principal)
	if err != nil {
		return api.DeskTicket{}, false, deskError(err)
	}
	out, err := a.view(ctx, v, got.ID)
	return out, created, err
}

func (a *deskAPI) view(ctx context.Context, v desk.Viewer, ref string) (api.DeskTicket, error) {
	d, err := a.engine.View(ctx, ref, v)
	if err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	return deskTicket(d), nil
}

func (a *deskAPI) Tickets(ctx context.Context, by api.DeskCaller, q api.DeskTicketQuery) ([]api.DeskTicketSummary, int, error) {
	v, err := viewer(by)
	if err != nil {
		return nil, 0, err
	}
	got, total, err := a.engine.Store.ListTickets(ctx, v, desk.TicketFilter{Mine: q.Mine, State: q.State}, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, deskError(err)
	}
	labels, err := a.engine.TicketLabels(ctx, got)
	if err != nil {
		return nil, 0, deskError(err)
	}
	out := []api.DeskTicketSummary{}
	for i := range got {
		out = append(out, ticketSummary(&got[i], labels[i]))
	}
	return out, total, nil
}

func (a *deskAPI) Ticket(ctx context.Context, by api.DeskCaller, ref string) (api.DeskTicket, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskTicket{}, err
	}
	return a.view(ctx, v, ref)
}

func (a *deskAPI) Comment(ctx context.Context, by api.DeskCaller, ref string, in api.DeskCommentInput) (api.DeskComment, bool, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskComment{}, false, err
	}
	id, err := a.engine.Store.TicketID(ctx, ref)
	if err != nil {
		return api.DeskComment{}, false, deskError(err)
	}
	c, created, err := a.engine.AddComment(ctx, id, desk.NewComment{Body: in.Body, Visibility: in.Visibility,
		IdempotencyKey: in.IdempotencyKey}, v)
	if err != nil {
		return api.DeskComment{}, false, deskError(err)
	}
	return deskComment(*c), created, nil
}

func (a *deskAPI) Approvals(ctx context.Context, by api.DeskCaller) ([]api.DeskWaiting, error) {
	v, err := viewer(by)
	if err != nil {
		return nil, err
	}
	got, err := a.engine.Inbox(ctx, v)
	if err != nil {
		return nil, deskError(err)
	}
	out := []api.DeskWaiting{}
	for _, w := range got {
		out = append(out, api.DeskWaiting{Ticket: ticketSummary(w.Ticket, w.Labels),
			Approval:   deskApproval(desk.LineView{ApprovalLine: w.Line, MayDecide: true}, w.Labels),
			Duplicates: deskDuplicates(w.Duplicates)})
	}
	return out, nil
}

func (a *deskAPI) Decide(ctx context.Context, by api.DeskCaller, ref, approval string, in api.DeskDecision) (api.DeskTicket, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskTicket{}, err
	}
	// Refused before anything is read: a program learns nothing of a ticket.
	if !v.Principal.Interactive {
		return api.DeskTicket{}, deskError(desk.ErrHumanOnly)
	}
	id, err := a.engine.Store.TicketID(ctx, ref)
	if err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	// The engine does not ask who sees the ticket.
	if _, err := a.engine.Store.TicketFor(ctx, id, v); err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	if _, err := a.engine.DecideRead(ctx, id, approval, desk.Verdict(in.Verdict), in.Reason, in.Digest, v.Principal); err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	return a.view(ctx, v, id)
}

func (a *deskAPI) Cancel(ctx context.Context, by api.DeskCaller, ref string) (api.DeskTicket, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskTicket{}, err
	}
	id, err := a.engine.Store.TicketID(ctx, ref)
	if err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	if _, err := a.engine.Cancel(ctx, id, v); err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	return a.view(ctx, v, id)
}

func (a *deskAPI) Upload(ctx context.Context, by api.DeskCaller, name string, content []byte) (api.DeskAttachment, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskAttachment{}, err
	}
	got, err := a.engine.Upload(ctx, v.Principal, name, content)
	if err != nil {
		return api.DeskAttachment{}, deskError(err)
	}
	return attachment(*got, nil), nil
}

func (a *deskAPI) Attach(ctx context.Context, by api.DeskCaller, ref string, in api.DeskAttach) (api.DeskTicket, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskTicket{}, err
	}
	id, err := a.engine.Store.TicketID(ctx, ref)
	if err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	if _, err := a.engine.AddAttachments(ctx, id, in.Uploads, v); err != nil {
		return api.DeskTicket{}, deskError(err)
	}
	return a.view(ctx, v, id)
}

func (a *deskAPI) Download(ctx context.Context, by api.DeskCaller, ref, id string) (api.DeskFile, error) {
	v, err := viewer(by)
	if err != nil {
		return api.DeskFile{}, err
	}
	ticket, err := a.engine.Store.TicketID(ctx, ref)
	if err != nil {
		return api.DeskFile{}, deskError(err)
	}
	got, content, err := a.engine.Download(ctx, ticket, id, v)
	if err != nil {
		return api.DeskFile{}, deskError(err)
	}
	return api.DeskFile{Name: got.Name, Disposition: desk.ContentDisposition(got.Name), MediaType: got.MediaType,
		Size: got.Size, SHA256: got.SHA256, Content: content}, nil
}

// attachment is a file as the API says it. first is the time of the first decision of a
// person on its ticket: a file added after it is marked, one added before, or at filing, is not.
func attachment(a desk.Attachment, first *time.Time) api.DeskAttachment {
	return api.DeskAttachment{ID: a.ID, Field: a.Field, Name: a.Name, MediaType: a.MediaType, Size: a.Size, SHA256: a.SHA256,
		AuthorEmail: a.CreatedByEmail, AuthorName: a.CreatedByName, CreatedAt: a.CreatedAt, AttachedAt: a.AttachedAt,
		AddedAfterApproval: first != nil && a.AttachedAt != nil && a.AttachedAt.After(*first)}
}

func ticketSummary(t *desk.Ticket, l desk.Labels) api.DeskTicketSummary {
	return api.DeskTicketSummary{ID: t.ID, Key: t.Key, Kind: t.Kind, Type: t.TypeKey, Title: t.Title,
		TitleText: deskText(l.Title), State: t.State,
		RequesterEmail: t.RequesterEmail, RequesterName: t.RequesterName, AmountCents: t.AmountCents, Currency: t.Currency,
		Version: t.Version, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

func deskTicket(d *desk.Details) api.DeskTicket {
	t := d.Ticket
	out := api.DeskTicket{
		DeskTicketSummary: ticketSummary(t, d.Labels), FiledByEmail: t.FiledByEmail, FiledVia: t.FiledVia,
		Answers: []api.DeskAnswer{}, Approvals: []api.DeskApproval{}, Tasks: []api.DeskTask{}, Comments: []api.DeskComment{}, Attachments: []api.DeskAttachment{},
		Duplicates: deskDuplicates(d.Duplicates), Allowed: d.Allowed, Blocked: []api.DeskBlocked{},
	}
	if t.ArrivalDate != "" || t.ArrivalEntity != "" {
		out.Arrival = &api.DeskArrival{Date: t.ArrivalDate, Entity: t.ArrivalEntity}
	}
	for _, a := range d.Answers {
		out.Answers = append(out.Answers, api.DeskAnswer{Field: a.Key, Kind: a.Kind, Label: deskText(a.Label), Value: a.Value,
			Choices: deskChoices(a.Choices), Currency: a.Currency})
	}
	for _, l := range d.Lines {
		out.Approvals = append(out.Approvals, deskApproval(l, d.Labels))
	}
	for _, k := range d.Tasks {
		out.Tasks = append(out.Tasks, deskTaskView(d.Type, k, d.TaskActions[k.ID], d.Labels))
	}
	for _, c := range d.Comments {
		out.Comments = append(out.Comments, deskComment(c))
	}
	first := d.FirstDecision()
	out.ApprovalDigest = d.ApprovalDigest
	for _, f := range d.Attachments {
		out.Attachments = append(out.Attachments, attachment(f, first))
	}
	for _, b := range d.Blocked {
		out.Blocked = append(out.Blocked, api.DeskBlocked{Action: b.Action, Reason: b.Reason})
	}
	return out
}

func deskApproval(l desk.LineView, words desk.Labels) api.DeskApproval {
	return api.DeskApproval{ID: l.ID, Stage: l.Stage, Group: l.Group, GroupLabel: deskText(words.Group(l.Group)),
		State: l.State, Holder: l.Holder, HolderLabel: deskText(words.Group(l.Holder)), Blocked: l.Blocked,
		RequestedAt: l.RequestedAt, DueAt: l.DueAt, DecidedAt: l.DecidedAt, DecidedByEmail: l.DecidedByEmail,
		DecidedByName: l.DecidedByName, Comment: l.Comment, MayDecide: l.MayDecide}
}

func deskComment(c desk.Comment) api.DeskComment {
	return api.DeskComment{ID: c.ID, Visibility: c.Visibility, Purpose: c.Purpose, AuthorKind: c.AuthorKind,
		AuthorEmail: c.AuthorEmail, AuthorName: c.AuthorName, Body: c.Body, CreatedAt: c.CreatedAt}
}

func deskDuplicates(ds []desk.Duplicate) []api.DeskDuplicate {
	out := []api.DeskDuplicate{}
	for _, d := range ds {
		out = append(out, api.DeskDuplicate{Key: d.Key, State: d.State, CreatedAt: d.CreatedAt})
	}
	return out
}
