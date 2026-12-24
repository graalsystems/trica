package api

import "net/http"

const tDesk = "desk"

// deskTicketStates are the states a list of tickets filters on.
var deskTicketStates = []string{"awaiting_approval", "open", "in_progress", "on_hold", "resolved", "closed", "rejected", "cancelled"}

// maxDeskBody bounds what a desk route reads: forms and notes are short.
const maxDeskBody = 128 << 10

// deskRoutes are the routes of the service desk. All of them but those under /desk/admin/
// are served on the portal listener too (ADR 0079). A server without a desk answers them
// with 404.
func (s *Server) deskRoutes() []route {
	ticket := param{Name: "id", In: "path", Desc: "Ticket identifier or key (REQ-000123).", Required: true, Schema: map[string]any{"type": "string"}}
	// read and write say what a desk route can answer beyond the usual.
	read := []int{http.StatusBadRequest, http.StatusNotFound}
	write := []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity}
	return []route{
		{Method: "GET", Path: "/desk/types", ID: "listDeskTypes", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "The catalogue: the request types the caller may file, for themself or for somebody else.",
			Responses: ok(DeskCatalogue{}), Errors: read, H: s.hDeskTypes},
		{Method: "GET", Path: "/desk/types/{type}", ID: "getDeskType", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "One request type with its form. A type the caller may not file is not found.",
			Params:    []param{{Name: "type", In: "path", Desc: "Key of the type.", Required: true, Schema: map[string]any{"type": "string"}}},
			Responses: ok(DeskType{}), Errors: read, H: s.hDeskType},
		{Method: "POST", Path: "/desk/tickets/preview", ID: "previewDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary: "What filing would do (title, amount, approval plan), refusing what filing would refuse. Writes nothing.",
			Body:    DeskFiling{}, MaxBody: maxDeskBody, Responses: ok(DeskPreview{}), Errors: write, H: s.hDeskPreview},
		{Method: "POST", Path: "/desk/tickets", ID: "createDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.create",
			Summary: "File a ticket. Only a person files.",
			Body:    DeskFiling{}, MaxBody: maxDeskBody,
			Responses: []response{{Status: http.StatusCreated, Desc: "Filed.", Body: DeskTicket{}},
				{Status: http.StatusOK, Desc: "Already filed under this idempotency key.", Body: DeskTicket{}}},
			Errors: write, H: s.hDeskCreate},
		{Method: "GET", Path: "/desk/tickets", ID: "listDeskTickets", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary: "The tickets the caller may see, newest first.",
			Params: list(qEnum("scope", "mine (default): the tickets the caller asked for or filed; visible: every ticket they may see.", "mine", "visible"),
				qEnum("state", "Only the tickets in this state.", deskTicketStates...)),
			Responses: ok(Page[DeskTicketSummary]{}), Errors: read, H: s.hDeskTickets},
		{Method: "GET", Path: "/desk/tickets/{id}", ID: "getDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "One ticket: its answers, approvals, tasks and comments, and what the caller may do now.",
			Params:    []param{ticket},
			Responses: ok(DeskTicket{}), Errors: read, H: s.hDeskTicket},
		{Method: "POST", Path: "/desk/tickets/{id}/comments", ID: "addDeskComment", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.comment",
			Summary: "Comment on a ticket. An internal note is written by who works the ticket.",
			Params:  []param{ticket}, Body: DeskCommentInput{}, MaxBody: maxDeskBody,
			Responses: []response{{Status: http.StatusCreated, Desc: "Written.", Body: DeskComment{}},
				{Status: http.StatusOK, Desc: "Already written under this idempotency key.", Body: DeskComment{}}},
			Errors: write, H: s.hDeskComment},
		{Method: "POST", Path: "/desk/tickets/{id}/cancel", ID: "cancelDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.cancel",
			Summary: "Withdraw a ticket: its requester only.",
			Params:  []param{ticket}, Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskCancel},
		{Method: "GET", Path: "/desk/approvals", ID: "listDeskApprovals", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "The inbox: the approval lines the caller may decide now.",
			Responses: ok(DeskInbox{}), Errors: read, H: s.hDeskApprovals},
		{Method: "POST", Path: "/desk/tickets/{id}/approvals/{approval}/decision", ID: "decideDeskApproval", Tag: tDesk,
			Action: ActionDeskUse, Portal: true, Mutating: true, Audit: "desk.approval.decide",
			Summary: "Approve or reject an approval line. The act of a signed-in person: an API token, a client-credentials token and a token exchanged for a person are refused (human-only).",
			Params:  []param{ticket, pathUUID("approval", "Identifier of the approval line.")}, Body: DeskDecision{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskDecide},
	}
}
