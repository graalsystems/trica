package api

import (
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
