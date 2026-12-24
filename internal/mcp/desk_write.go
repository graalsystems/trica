package mcp

// The two write tools of the desk: filing, which only a person does, and an internal note.
// Both take an idempotency key, so that a call repeated after a lost answer writes once.

import (
	"github.com/graalsystems/trica/internal/desk"
)

func (s *Server) toolDeskOpen(t *tc, in deskOpenArgs) (deskOpened, error) {
	t.target = auditTarget(in.Type)
	by, err := t.deskViewer()
	if err != nil {
		return deskOpened{}, err
	}
	if in.WorkItemKey != "" && !identifierValue.MatchString(in.WorkItemKey) {
		return deskOpened{}, invalidArg("work_item_key", "is not an identifier")
	}
	sub := desk.Submission{Type: in.Type, Answers: in.Answers, Via: desk.ViaMCP, IdempotencyKey: in.ActionKey,
		WorkItem: in.WorkItemKey}
	if !in.Confirm {
		got, approvers, err := s.cfg.Desk.Plan(t.ctx, sub, by.Principal)
		if err != nil {
			return deskOpened{}, err
		}
		plan := &deskPlan{Type: got.Type, Title: got.Title, State: got.State, AmountCents: got.AmountCents,
			Currency: got.Currency, RequesterEmail: got.RequesterEmail, Approvals: []deskPlanLine{}}
		for i, l := range got.Approvals {
			plan.Approvals = append(plan.Approvals, deskPlanLine{Stage: l.Stage, Group: l.Group, Holder: l.Holder,
				Blocked: l.Blocked, Approvers: append([]string{}, approvers[i]...)})
		}
		return deskOpened{Preview: true, Plan: plan}, nil
	}
	if in.ActionKey == "" {
		return deskOpened{}, invalidArg("action_key", "is required when confirm is true")
	}
	filed, created, err := s.cfg.Desk.File(t.ctx, sub, by.Principal)
	if err != nil {
		return deskOpened{}, err
	}
	t.target = filed.Key
	d, err := s.cfg.Desk.View(t.ctx, filed.ID, by)
	if err != nil {
		return deskOpened{}, err
	}
	summary := summaryOf(d, by)
	return deskOpened{Created: created, Ticket: &summary}, nil
}

func (s *Server) toolDeskComment(t *tc, in deskCommentArgs) (deskNoted, error) {
	t.target = auditTarget(in.Ticket)
	by, err := t.deskViewer()
	if err != nil {
		return deskNoted{}, err
	}
	note, created, err := s.cfg.Desk.Note(t.ctx, in.Ticket, desk.NewNote{Body: in.Body, Purpose: in.Purpose,
		ExpectedVersion: in.ExpectedVersion, ActionKey: in.ActionKey, WorkItem: in.WorkItemKey}, by)
	if err != nil {
		return deskNoted{}, err
	}
	d, err := s.cfg.Desk.View(t.ctx, in.Ticket, by)
	if err != nil {
		return deskNoted{}, err
	}
	// The note back, cut as in a ticket, so that the answer stays small.
	return deskNoted{Created: created, Comment: commentOf(*note, maxDeskText), Ticket: summaryOf(d, by)}, nil
}
