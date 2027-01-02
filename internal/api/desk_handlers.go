package api

import (
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// deskCaller is who asks the desk, after the server was found to have one.
func (s *Server) deskCaller(c *call) (DeskCaller, error) {
	if s.desk == nil {
		return DeskCaller{}, notFound("this server has no service desk")
	}
	return DeskCaller{Principal: c.p, Admin: s.auth.Allow(c.p, ActionDeskAdmin, "", "")}, nil
}

func (s *Server) hDeskTypes(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Types(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskType(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Type(c.ctx(), by, c.r.PathValue("type"))
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskPreview(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	var in DeskFiling
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	out, err := s.desk.Preview(c.ctx(), by, in)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

// The audit records of the desk name tickets, lines and states, and never carry what
// somebody wrote.

func (s *Server) hDeskCreate(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	var in DeskFiling
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	out, created, err := s.desk.File(c.ctx(), by, in)
	if err != nil {
		return err
	}
	c.audited("desk.ticket.create", "desk/tickets/"+out.Key, map[string]any{"ticket": out.ID, "state": out.State, "created": created})
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return c.json(status, out)
}

func (s *Server) hDeskTickets(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	pp, err := parsePage(c.r)
	if err != nil {
		return err
	}
	q := c.r.URL.Query()
	in := DeskTicketQuery{Mine: true, State: q.Get("state"), Limit: pp.Limit, Offset: pp.Offset}
	if in.State != "" && !slices.Contains(deskTicketStates, in.State) {
		return badRequest("state is one of %s", strings.Join(deskTicketStates, ", "))
	}
	switch q.Get("scope") {
	case "", "mine":
	case "visible":
		in.Mine = false
	default:
		return badRequest("scope is mine or visible")
	}
	items, total, err := s.desk.Tickets(c.ctx(), by, in)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, Page[DeskTicketSummary]{Items: items, Total: total, Limit: pp.Limit, Offset: pp.Offset})
}

func (s *Server) hDeskTicket(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Ticket(c.ctx(), by, c.r.PathValue("id"))
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskComment(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	var in DeskCommentInput
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	out, created, err := s.desk.Comment(c.ctx(), by, c.r.PathValue("id"), in)
	if err != nil {
		return err
	}
	c.audited("desk.ticket.comment", c.r.URL.Path, map[string]any{"comment": out.ID, "visibility": out.Visibility,
		"length": strconv.Itoa(len(in.Body))})
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return c.json(status, out)
}

func (s *Server) hDeskCancel(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Cancel(c.ctx(), by, c.r.PathValue("id"))
	if err != nil {
		return err
	}
	c.audited("desk.ticket.cancel", "desk/tickets/"+out.Key, map[string]any{"ticket": out.ID, "state": out.State})
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskApprovals(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	items, err := s.desk.Approvals(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, DeskInbox{Items: items})
}

func (s *Server) hDeskDecide(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	approval, err := parseUUID(c.r.PathValue("approval"), "approval")
	if err != nil {
		return err
	}
	var in DeskDecision
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	// Named before the desk answers, so that a refused decision is on record too.
	c.audited("desk.approval.decide", c.r.URL.Path, map[string]any{"approval": approval})
	out, err := s.desk.Decide(c.ctx(), by, c.r.PathValue("id"), approval, in)
	if err != nil {
		return err
	}
	c.audited("desk.approval.decide", "desk/tickets/"+out.Key, map[string]any{"ticket": out.ID, "approval": approval,
		"verdict": in.Verdict, "state": out.State})
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskUpload(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	// The name is data and is in no record: the size is.
	content, err := io.ReadAll(c.r.Body)
	if err != nil {
		return err // a body over the limit is a 413 (see classify)
	}
	c.audited("desk.attachment.upload", c.r.URL.Path, map[string]any{"size": len(content)})
	out, err := s.desk.Upload(c.ctx(), by, c.r.URL.Query().Get("name"), content)
	if err != nil {
		return err
	}
	c.audited("desk.attachment.upload", "desk/attachments/"+out.ID, map[string]any{"attachment": out.ID, "size": out.Size, "sha256": out.SHA256})
	return c.json(http.StatusCreated, out)
}

func (s *Server) hDeskAttach(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	var in DeskAttach
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	c.audited("desk.ticket.attachment", c.r.URL.Path, map[string]any{"uploads": len(in.Uploads)})
	out, err := s.desk.Attach(c.ctx(), by, c.r.PathValue("id"), in)
	if err != nil {
		return err
	}
	c.audited("desk.ticket.attachment", "desk/tickets/"+out.Key, map[string]any{"ticket": out.ID, "uploads": len(in.Uploads)})
	return c.json(http.StatusCreated, out)
}

// hDeskDownload serves bytes somebody else wrote to a browser: as a download, of the type
// the content was found to be, which the browser is told not to second-guess.
func (s *Server) hDeskDownload(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	attachment, err := parseUUID(c.r.PathValue("attachment"), "attachment")
	if err != nil {
		return err
	}
	f, err := s.desk.Download(c.ctx(), by, c.r.PathValue("id"), attachment)
	if err != nil {
		return err
	}
	h := c.w.Header()
	h.Set("Content-Type", f.MediaType)
	h.Set("Content-Disposition", f.Disposition)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	h.Set("ETag", `"sha256-`+f.SHA256+`"`)
	h.Set("Content-Length", strconv.Itoa(len(f.Content)))
	c.w.WriteHeader(http.StatusOK)
	_, _ = c.w.Write(f.Content)
	return nil
}

func (s *Server) hDeskQueue(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	items, err := s.desk.Work(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, DeskQueue{Items: items})
}

// deskTask reads the caller and the task a route names.
func (s *Server) deskTask(c *call) (DeskCaller, string, error) {
	by, err := s.deskCaller(c)
	if err != nil {
		return by, "", err
	}
	task, err := parseUUID(c.r.PathValue("task"), "task")
	return by, task, err
}

func (s *Server) hDeskHandoff(c *call) error {
	by, task, err := s.deskTask(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Handoff(c.ctx(), by, c.r.PathValue("id"), task)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

// deskChange answers a route that changes a ticket with the ticket. The record names the
// request first, so that a refused one is on record too, then the ticket.
func deskChange[T any](c *call, action string, details map[string]any, change func(in T) (DeskTicket, error)) error {
	var in T
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	c.audited(action, c.r.URL.Path, details)
	out, err := change(in)
	if err != nil {
		return err
	}
	done := map[string]any{"ticket": out.ID, "state": out.State}
	maps.Copy(done, details)
	c.audited(action, "desk/tickets/"+out.Key, done)
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskSend(c *call) error {
	by, task, err := s.deskTask(c)
	if err != nil {
		return err
	}
	return deskChange(c, "desk.task.send", map[string]any{"task": task}, func(in DeskSend) (DeskTicket, error) {
		return s.desk.Send(c.ctx(), by, c.r.PathValue("id"), task, in)
	})
}

func (s *Server) hDeskReference(c *call) error {
	by, task, err := s.deskTask(c)
	if err != nil {
		return err
	}
	return deskChange(c, "desk.task.reference", map[string]any{"task": task}, func(in DeskReference) (DeskTicket, error) {
		return s.desk.SetReference(c.ctx(), by, c.r.PathValue("id"), task, in)
	})
}

func (s *Server) hDeskComplete(c *call) error {
	by, task, err := s.deskTask(c)
	if err != nil {
		return err
	}
	return deskChange(c, "desk.task.complete", map[string]any{"task": task}, func(in DeskCompletion) (DeskTicket, error) {
		return s.desk.Complete(c.ctx(), by, c.r.PathValue("id"), task, in)
	})
}

func (s *Server) hDeskReopen(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	return deskChange(c, "desk.ticket.reopen", map[string]any{}, func(in DeskTurn) (DeskTicket, error) {
		return s.desk.Reopen(c.ctx(), by, c.r.PathValue("id"), in)
	})
}

func (s *Server) hDeskResolve(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	return deskChange(c, "desk.ticket.resolve", map[string]any{}, func(in DeskTurn) (DeskTicket, error) {
		return s.desk.Resolve(c.ctx(), by, c.r.PathValue("id"), in)
	})
}

func (s *Server) hDeskDefinitions(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	out, err := s.desk.Definitions(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskReload(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	c.audited("desk.definitions.reload", "desk/definitions", map[string]any{})
	out, err := s.desk.Reload(c.ctx(), by)
	if err != nil {
		return err
	}
	c.audited("desk.definitions.reload", "desk/definitions", map[string]any{"revision": out.Revision, "activated": out.Activated})
	return c.json(http.StatusOK, out)
}

func (s *Server) hDeskReassign(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	approval, err := parseUUID(c.r.PathValue("approval"), "approval")
	if err != nil {
		return err
	}
	return deskChange(c, "desk.approval.reassign", map[string]any{"approval": approval}, func(in DeskReassignment) (DeskTicket, error) {
		return s.desk.Reassign(c.ctx(), by, c.r.PathValue("id"), approval, in)
	})
}

func (s *Server) hDeskIdentities(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	items, err := s.desk.Identities(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, DeskIdentities{Items: items})
}

// The record of a confirmation names the account, never the address.
func (s *Server) hDeskConfirmIdentity(c *call) error {
	by, err := s.deskCaller(c)
	if err != nil {
		return err
	}
	var in DeskIdentityConfirmation
	if err := decodeStrict(c.r.Body, &in); err != nil {
		return err
	}
	c.audited("desk.identity.confirm", "desk/identities", map[string]any{"subject": in.Subject})
	if err := s.desk.ConfirmIdentity(c.ctx(), by, in); err != nil {
		return err
	}
	items, err := s.desk.Identities(c.ctx(), by)
	if err != nil {
		return err
	}
	return c.json(http.StatusOK, DeskIdentities{Items: items})
}
