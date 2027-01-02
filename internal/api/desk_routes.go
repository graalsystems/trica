package api

import "net/http"

const tDesk = "desk"

// deskTicketStates are the states a list of tickets filters on.
var deskTicketStates = []string{"awaiting_approval", "open", "in_progress", "on_hold", "resolved", "closed", "rejected", "cancelled"}

// maxDeskBody bounds what a desk route reads: forms and notes are short.
const maxDeskBody = 128 << 10

// MaxDeskUpload bounds the body of an upload: a file of 10 MiB and a little slack, so that a
// file one byte over is refused by the desk with its own problem and a body far over is cut
// off by the reader, never held in memory. The limit of the other routes is not touched.
const MaxDeskUpload = 10<<20 + 64<<10

// deskFileTypes are the media types of the files the desk keeps, as they are served.
var deskFileTypes = []string{"application/pdf", "image/png", "image/jpeg", "text/plain"}

// deskRoutes are the routes of the service desk. All of them but those under /desk/admin/
// are served on the portal listener too (ADR 0079). A server without a desk answers them
// with 404.
func (s *Server) deskRoutes() []route {
	ticket := param{Name: "id", In: "path", Desc: "Ticket identifier or key (REQ-000123).", Required: true, Schema: map[string]any{"type": "string"}}
	task := pathUUID("task", "Identifier of the task.")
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
		{Method: "POST", Path: "/desk/attachments", ID: "uploadDeskAttachment", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.attachment.upload",
			Summary:    "Upload a file, the bytes themselves as the body (10 MiB at most). It is kept as a pending upload of the caller, who then references it when filing or on a ticket; one nobody references is purged after 24 hours. Only PDF, PNG, JPEG and plain text, decided from the content and never from the name or the header. Only a person uploads.",
			Params:     []param{qStr("name", "The name of the file, as the person knows it: data, at most 255 characters.", true)},
			BodyBinary: append([]string{"application/octet-stream"}, deskFileTypes...), MaxBody: MaxDeskUpload,
			Responses: []response{{Status: http.StatusCreated, Desc: "Kept, pending.", Body: DeskAttachment{}}},
			Errors: []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType,
				http.StatusUnprocessableEntity, http.StatusTooManyRequests}, H: s.hDeskUpload},
		{Method: "POST", Path: "/desk/tickets/{id}/attachments", ID: "addDeskAttachments", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.attachment",
			Summary: "Attach pending uploads of the caller to a ticket they see, as whoever may comment does. A ticket that is over takes none. The approval digest of the ticket changes.",
			Params:  []param{ticket}, Body: DeskAttach{}, MaxBody: maxDeskBody,
			Responses: []response{{Status: http.StatusCreated, Desc: "Attached.", Body: DeskTicket{}}},
			Errors:    write, H: s.hDeskAttach},
		{Method: "GET", Path: "/desk/tickets/{id}/attachments/{attachment}", ID: "downloadDeskAttachment", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "Download an attachment, for whoever sees its ticket: always as a download (Content-Disposition: attachment, X-Content-Type-Options: nosniff), never inline. Anybody else, and an unknown identifier, get the same 404.",
			Params:    []param{ticket, pathUUID("attachment", "Identifier of the attachment.")},
			Responses: []response{{Status: http.StatusOK, Desc: "The file.", Binary: deskFileTypes}},
			Errors:    read, H: s.hDeskDownload},
		{Method: "GET", Path: "/desk/approvals", ID: "listDeskApprovals", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "The inbox: the approval lines the caller may decide now.",
			Responses: ok(DeskInbox{}), Errors: read, H: s.hDeskApprovals},
		{Method: "POST", Path: "/desk/tickets/{id}/approvals/{approval}/decision", ID: "decideDeskApproval", Tag: tDesk,
			Action: ActionDeskUse, Portal: true, Mutating: true, Audit: "desk.approval.decide",
			Summary: "Approve or reject an approval line. The act of a signed-in person: an API token, a client-credentials token and a token exchanged for a person are refused (human-only).",
			Params:  []param{ticket, pathUUID("approval", "Identifier of the approval line.")}, Body: DeskDecision{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskDecide},

		{Method: "GET", Path: "/desk/tasks", ID: "listDeskTasks", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "The work queue: the unfinished tasks of the caller's groups.",
			Responses: ok(DeskQueue{}), Errors: read, H: s.hDeskQueue},
		{Method: "GET", Path: "/desk/tickets/{id}/tasks/{task}/handoff", ID: "getDeskHandoff", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Summary:   "The exact text that sending an external task would hand to its provider. Writes nothing.",
			Params:    []param{ticket, task},
			Responses: ok(DeskHandoff{}), Errors: write, H: s.hDeskHandoff},
		{Method: "POST", Path: "/desk/tickets/{id}/tasks/{task}/send", ID: "sendDeskTask", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.task.send",
			Summary: "Hand an external task to its provider, once. The act of a signed-in person who read the text: its digest is refused when the text changed.",
			Params:  []param{ticket, task}, Body: DeskSend{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskSend},
		{Method: "PUT", Path: "/desk/tickets/{id}/tasks/{task}/reference", ID: "setDeskTaskReference", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.task.reference",
			Summary: "Record or correct the reference the provider gave for a task it holds.",
			Params:  []param{ticket, task}, Body: DeskReference{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskReference},
		{Method: "POST", Path: "/desk/tickets/{id}/tasks/{task}/complete", ID: "completeDeskTask", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.task.complete",
			Summary: "Record a task as done, by a member of its group. The last one resolves the ticket.",
			Params:  []param{ticket, task}, Body: DeskCompletion{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskComplete},
		{Method: "POST", Path: "/desk/tickets/{id}/reopen", ID: "reopenDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.reopen",
			Summary: "Put a resolved ticket back in progress, within 7 days of its resolution.",
			Params:  []param{ticket}, Body: DeskTurn{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskReopen},
		{Method: "POST", Path: "/desk/tickets/{id}/resolve", ID: "resolveDeskTicket", Tag: tDesk, Action: ActionDeskUse, Portal: true,
			Mutating: true, Audit: "desk.ticket.resolve",
			Summary: "Resolve a ticket whose tasks are all finished, such as a reopened one.",
			Params:  []param{ticket}, Body: DeskTurn{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskResolve},

		{Method: "GET", Path: "/desk/admin/definitions", ID: "getDeskDefinitions", Tag: tDesk, Action: ActionDeskAdmin,
			Summary:   "The definitions in force, and what the definitions directory holds now.",
			Responses: ok(DeskDefinitions{}), Errors: read, H: s.hDeskDefinitions},
		{Method: "POST", Path: "/desk/admin/definitions/reload", ID: "reloadDeskDefinitions", Tag: tDesk, Action: ActionDeskAdmin,
			Mutating: true, Audit: "desk.definitions.reload",
			Summary:   "Activate the definitions of the directory. The act of a signed-in person.",
			Responses: ok(DeskReload{}), Errors: write, H: s.hDeskReload},
		{Method: "POST", Path: "/desk/admin/tickets/{id}/approvals/{approval}/reassign", ID: "reassignDeskApproval", Tag: tDesk,
			Action: ActionDeskAdmin, Mutating: true, Audit: "desk.approval.reassign",
			Summary: "Move a requested approval line to another group, with a reason. The act of a signed-in administrator who is neither the requester nor the filer.",
			Params:  []param{ticket, pathUUID("approval", "Identifier of the approval line.")}, Body: DeskReassignment{}, MaxBody: maxDeskBody,
			Responses: ok(DeskTicket{}), Errors: write, H: s.hDeskReassign},
		{Method: "GET", Path: "/desk/admin/identities", ID: "listDeskIdentities", Tag: tDesk, Action: ActionDeskAdmin,
			Summary:   "Accounts presenting an address that another account holds.",
			Responses: ok(DeskIdentities{}), Errors: read, H: s.hDeskIdentities},
		{Method: "POST", Path: "/desk/admin/identities/confirm", ID: "confirmDeskIdentity", Tag: tDesk, Action: ActionDeskAdmin,
			Mutating: true, Audit: "desk.identity.confirm",
			Summary: "Give an address to an account in conflict for it; the account that held it loses it. The act of a signed-in administrator, for somebody else.",
			Body:    DeskIdentityConfirmation{}, MaxBody: maxDeskBody, Responses: ok(DeskIdentities{}), Errors: write, H: s.hDeskConfirmIdentity},
	}
}
