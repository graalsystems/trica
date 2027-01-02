package mcp

// The read tools of the desk.

import (
	"slices"
	"strings"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// Page sizes.
const (
	searchDefault, searchMax   = 20, 50
	optionsDefault, optionsMax = 50, 100
	// inlineOptions is the most options a field's description carries itself.
	inlineOptions = 20
)

func (s *Server) toolDeskWhoami(t *tc, _ deskNoArgs) (deskWhoami, error) {
	by, err := t.deskViewer()
	if err != nil {
		return deskWhoami{}, err
	}
	got, err := s.cfg.Desk.Identify(t.ctx, by)
	if err != nil {
		return deskWhoami{}, err
	}
	out := deskWhoami{Kind: "person", Email: got.Email, Name: untrusted(by.Principal.Name, authorUser, maxDeskText),
		Source: got.Source, Groups: append([]string{}, got.Groups...), Revision: got.Revision}
	if got.Agent {
		out.Kind = authorAgent
	}
	return out, nil
}

func (s *Server) toolDeskTypes(t *tc, _ deskNoArgs) (deskTypes, error) {
	by, err := t.deskViewer()
	if err != nil {
		return deskTypes{}, err
	}
	revision, offered, err := s.cfg.Desk.Types(t.ctx, by)
	if err != nil {
		return deskTypes{}, err
	}
	out := deskTypes{Revision: revision, Types: []deskType{}}
	for _, o := range offered {
		out.Types = append(out.Types, deskTypeOf(o))
	}
	// Descriptions go first when there are very many types.
	for i := len(out.Types) - 1; i >= 0 && !fits(out); i-- {
		out.Types[i].Description = map[string]string{}
	}
	return out, nil
}

func deskTypeOf(o desk.Offered) deskType {
	return deskType{Key: o.Type.Key, Kind: o.Type.Kind, Title: labels(o.Type.Title), Description: labels(o.Type.Description),
		Category: o.Type.Category, MayFile: o.MayFile, MayFileForOthers: o.MayFileForOthers, AgentMode: o.Type.AgentMode()}
}

func labels(t desk.Text) map[string]string {
	out := map[string]string{}
	for k, v := range t {
		out[k] = v
	}
	return out
}

func optionsOf(cs []desk.Choice) []deskOption {
	out := []deskOption{}
	for _, c := range cs {
		out = append(out, deskOption{Key: c.Key, Label: labels(c.Label), PriceCents: c.PriceCents, Currency: c.Currency,
			Tags: append([]string{}, c.Tags...)})
	}
	return out
}

func (s *Server) toolDeskDescribe(t *tc, in deskTypeArgs) (deskTypeDetail, error) {
	t.target = auditTarget(in.Type)
	by, err := t.deskViewer()
	if err != nil {
		return deskTypeDetail{}, err
	}
	revision, o, err := s.describe(t, in.Type, by)
	if err != nil {
		return deskTypeDetail{}, err
	}
	out := deskTypeDetail{Revision: revision, Type: deskTypeOf(*o), AmountFrom: o.Type.AmountFrom, Fields: []deskField{}}
	for _, f := range o.Type.Fields {
		field := deskField{Key: f.Key, Kind: f.Kind, Label: labels(f.Label), Help: labels(f.Help), Required: f.Required,
			MaxLength: f.MaxLength, Currency: f.Currency, ShareWithProvider: f.ShareWithProvider, Source: f.Source,
			OptionCount: len(o.Choices[f.Key]), Options: []deskOption{}}
		if field.OptionCount <= inlineOptions {
			field.Options = optionsOf(o.Choices[f.Key])
		}
		out.Fields = append(out.Fields, field)
	}
	for i := len(out.Fields) - 1; i >= 0 && !fits(out); i-- {
		out.Fields[i].Options = []deskOption{}
	}
	return out, nil
}

// describe is one of the types the caller is offered.
func (s *Server) describe(t *tc, key string, by desk.Viewer) (int, *desk.Offered, error) {
	revision, all, err := s.cfg.Desk.Types(t.ctx, by)
	if err != nil {
		return 0, nil, err
	}
	for i := range all {
		if all[i].Type.Key == key {
			return revision, &all[i], nil
		}
	}
	return 0, nil, store.ErrNotFound
}

// auditTarget keeps an identifier as the target of an audit entry, never anything else.
func auditTarget(ref string) string {
	if identifierValue.MatchString(ref) {
		return ref
	}
	return ""
}

func (s *Server) toolDeskOptions(t *tc, in deskOptionsArgs) (deskOptions, error) {
	t.target = auditTarget(in.Type)
	limit, offset, err := deskPage(in.Limit, in.Offset, optionsDefault, optionsMax)
	if err != nil {
		return deskOptions{}, err
	}
	by, err := t.deskViewer()
	if err != nil {
		return deskOptions{}, err
	}
	_, o, err := s.describe(t, in.Type, by)
	if err != nil {
		return deskOptions{}, err
	}
	if i := slices.IndexFunc(o.Type.Fields, func(f desk.Field) bool { return f.Key == in.Field && f.Kind == "object" }); i >= 0 {
		return s.deskDevices(t, by, in, limit, offset)
	}
	all, ok := o.Choices[in.Field]
	if !ok {
		return deskOptions{}, invalidArg("field", "is not a choice field of this type")
	}
	if q := strings.ToLower(in.Query); q != "" {
		all = slices.DeleteFunc(slices.Clone(all), func(c desk.Choice) bool {
			for _, l := range c.Label {
				if strings.Contains(strings.ToLower(l), q) {
					return false
				}
			}
			return !strings.Contains(strings.ToLower(c.Key), q)
		})
	}
	out := deskOptions{Total: len(all), Options: []deskOption{}}
	end := min(offset+limit, len(all))
	if offset < end {
		out.Options = optionsOf(all[offset:end])
	}
	for len(out.Options) > 1 && !fits(out) {
		out.Options = out.Options[:len(out.Options)/2]
	}
	if next := offset + len(out.Options); next < len(all) {
		out.NextOffset = next
	}
	return out, nil
}

// deskDevices lists the devices of an object field by the function of the REST API: the
// person's, or those of in.For when the type lets the caller file on behalf.
func (s *Server) deskDevices(t *tc, by desk.Viewer, in deskOptionsArgs, limit, offset int) (deskOptions, error) {
	got, err := s.cfg.Desk.Options(t.ctx, by.Principal, in.Type, in.Field, in.For, in.Query)
	if err != nil {
		return deskOptions{}, err
	}
	out := deskOptions{Total: len(got), Options: []deskOption{}, Devices: []deskDevice{}}
	end := min(offset+limit, len(got))
	for i := offset; i < end; i++ {
		d := got[i]
		out.Devices = append(out.Devices, deskDevice{ID: d.ID, Name: d.Name, Model: d.Model, OS: d.OS, Serial: d.Serial})
	}
	if end < len(got) {
		out.NextOffset = end
	}
	return out, nil
}

func invalidArg(name, message string) error {
	return &desk.InvalidForm{Errors: []desk.FieldError{{Field: name, Message: message}}}
}

func deskPage(limit, offset, def, most int) (int, int, error) {
	if limit == 0 {
		limit = def
	}
	if limit < 1 || limit > most || offset < 0 {
		return 0, 0, invalidArg("limit", "or offset is out of range")
	}
	return limit, offset, nil
}

func (s *Server) toolDeskSearch(t *tc, in deskSearchArgs) (deskSearch, error) {
	limit, offset, err := deskPage(in.Limit, in.Offset, searchDefault, searchMax)
	if err != nil {
		return deskSearch{}, err
	}
	by, err := t.deskViewer()
	if err != nil {
		return deskSearch{}, err
	}
	got, total, err := s.cfg.Desk.Search(t.ctx, by,
		desk.SearchFilter{TicketFilter: desk.TicketFilter{Mine: in.Mine, State: in.State}, Type: in.Type, Query: in.Query},
		limit, offset)
	if err != nil {
		return deskSearch{}, err
	}
	out := deskSearch{Total: total, Tickets: []deskSummary{}}
	for i := range got {
		d, err := s.cfg.Desk.View(t.ctx, got[i].ID, by)
		if err != nil {
			return deskSearch{}, err
		}
		out.Tickets = append(out.Tickets, summaryOf(d, by))
		if !fits(out) && len(out.Tickets) > 1 {
			out.Tickets = out.Tickets[:len(out.Tickets)-1]
			break
		}
	}
	if next := offset + len(out.Tickets); next < total {
		out.NextOffset = next
	}
	return out, nil
}

// What the tools say may or may not be done, beside the engine's own words.
const (
	actSend         = "send"
	actCompleteTask = "complete_task"
	reasonNotInside = "not-in-group"
)

// standing says what the caller may do on a ticket through these tools: write an internal
// note when they work it. Everything else that could be done now is a person's, in the
// console, or not theirs at all.
func standing(d *desk.Details) ([]string, []DeskBlocked) {
	allowed, blocked := []string{}, []DeskBlocked{}
	humanOnly := desk.ErrHumanOnly.Error()
	block := func(action, reason string) { blocked = append(blocked, DeskBlocked{Action: action, Reason: reason}) }
	if d.Insider {
		allowed = append(allowed, desk.ActCommentInternal)
	} else {
		block(desk.ActCommentInternal, reasonNotInside)
	}
	// A public text of a program is a draft that a person publishes.
	block(desk.ActComment, humanOnly)
	for _, a := range d.Allowed {
		if a == desk.ActDecide || a == desk.ActCancel {
			block(a, humanOnly)
		}
	}
	for _, b := range d.Blocked {
		block(b.Action, b.Reason)
	}
	switch d.Ticket.State {
	case desk.StateOpen, desk.StateInProgress, desk.StateOnHold:
		open := func(kind string) bool {
			return slices.ContainsFunc(d.Tasks, func(k desk.TicketTask) bool { return k.Kind == kind && k.State == desk.TaskOpen })
		}
		if open(desk.TaskExternal) {
			block(actSend, humanOnly)
		}
		if open(desk.TaskInternal) {
			block(actCompleteTask, humanOnly)
		}
	}
	return allowed, blocked
}

func summaryOf(d *desk.Details, _ desk.Viewer) deskSummary {
	k := d.Ticket
	allowed, blocked := standing(d)
	return deskSummary{ID: k.ID, Key: k.Key, Kind: k.Kind, Type: k.TypeKey, Title: k.Title, State: k.State, Version: k.Version,
		RequesterEmail: k.RequesterEmail, AmountCents: k.AmountCents, Currency: k.Currency,
		CreatedAt: instant(k.CreatedAt), UpdatedAt: instant(k.UpdatedAt), Allowed: allowed, Blocked: blocked}
}

func (s *Server) toolDeskTicket(t *tc, in deskTicketArgs) (deskTicket, error) {
	t.target = auditTarget(in.Ticket)
	by, err := t.deskViewer()
	if err != nil {
		return deskTicket{}, err
	}
	d, err := s.cfg.Desk.View(t.ctx, in.Ticket, by)
	if err != nil {
		return deskTicket{}, err
	}
	return boundedTicket(d, by), nil
}

// boundedTicket is the answer of desk_get_ticket, within maxDeskAnswer: the oldest comments
// go first, then the texts are cut shorter.
func boundedTicket(d *desk.Details, by desk.Viewer) deskTicket {
	limit, omitted := maxDeskText, 0
	for {
		out := ticketOf(d, by, limit, omitted)
		switch {
		case fits(out):
			return out
		case omitted < len(d.Comments):
			omitted += max((len(d.Comments)-omitted)/4, 1)
		case limit > 50:
			limit /= 2
		default:
			return out
		}
	}
}

func ticketOf(d *desk.Details, by desk.Viewer, limit, omitted int) deskTicket {
	k := d.Ticket
	out := deskTicket{
		Ticket: summaryOf(d, by), RequesterName: untrusted(k.RequesterName, authorUser, limit),
		ArrivalDate: k.ArrivalDate, ArrivalEntity: untrusted(k.ArrivalEntity, authorUser, limit),
		FiledByEmail: k.FiledByEmail, FiledVia: k.FiledVia,
		Answers: []deskAnswer{}, Approvals: []deskApproval{}, Tasks: []deskTask{}, Comments: []deskComment{},
		CommentsOmitted: omitted, Duplicates: []deskDuplicate{},
	}
	for _, a := range d.Answers {
		got := deskAnswer{Field: a.Key, Kind: a.Kind, Label: labels(a.Label), Currency: a.Currency}
		if text, ok := a.Value.(string); ok && (a.Kind == "text" || a.Kind == "long_text") {
			got.Text = untrusted(text, authorUser, limit)
		} else if m, ok := a.Value.(map[string]any); ok && a.Kind == "object" {
			// The words of a person are data; a device is what the inventory said.
			if words, _ := m["text"].(string); words != "" {
				got.Text = untrusted(words, authorUser, limit)
			} else {
				got.Value = a.Value
			}
		} else {
			got.Value = a.Value
		}
		out.Answers = append(out.Answers, got)
	}
	for _, l := range d.Lines {
		out.Approvals = append(out.Approvals, deskApproval{ID: l.ID, Stage: l.Stage, Group: l.Group, Holder: l.Holder,
			State: l.State, Blocked: l.Blocked, DecidedByEmail: l.DecidedByEmail, Reason: untrusted(l.Comment, authorUser, limit)})
	}
	for _, task := range d.Tasks {
		label := map[string]string{}
		// A task keeps the position its type gave it.
		if d.Type != nil && task.Seq <= len(d.Type.Tasks) {
			label = labels(d.Type.Tasks[task.Seq-1].Label)
		}
		out.Tasks = append(out.Tasks, deskTask{Key: task.Key, Label: label, Kind: task.Kind, Group: task.Group,
			Provider: task.Provider, State: task.State, ExternalRef: task.ExternalRef,
			HandoffText: untrusted(task.HandoffText, authorSystem, limit), ResultNote: untrusted(task.ResultNote, authorUser, limit)})
	}
	for _, c := range d.Comments[omitted:] {
		out.Comments = append(out.Comments, commentOf(c, limit))
	}
	for _, x := range d.Duplicates {
		out.Duplicates = append(out.Duplicates, deskDuplicate{Key: x.Key, State: x.State})
	}
	return out
}

func commentOf(c desk.Comment, limit int) deskComment {
	body := untrusted(c.Body, authorKind(c.AuthorKind), limit)
	if body == nil {
		body = &Untrusted{Untrusted: true, AuthorKind: authorKind(c.AuthorKind)}
	}
	return deskComment{ID: c.ID, CreatedAt: instant(c.CreatedAt), Visibility: c.Visibility, Purpose: c.Purpose,
		AuthorEmail: c.AuthorEmail, Body: body}
}
