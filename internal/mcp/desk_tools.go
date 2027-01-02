package mcp

import gosdk "github.com/modelcontextprotocol/go-sdk/mcp"

// Descriptions of the desk tools. They are part of the definitions a client approves.
const (
	descDeskWhoami   = "Who you are to the service desk: a person or a software agent, and the desk groups you are in."
	descDeskTypes    = "The request types of the service desk: those you may file as a person, those software agents may work for an agent."
	descDeskDescribe = "The form of one request type: its fields, what they accept and the options of the short choice fields. An object field offers devices of the inventory: ask desk_lookup_options for them."
	descDeskOptions  = "The options of a choice field of a request type, with their prices, filtered and paginated; for an object field, the devices of the person you act for, or of the person in for when the type lets you file on behalf (name, model, operating system, serial number)."
	descDeskSearch   = "The tickets you may see, newest first, with what you may do on each."
	descDeskTicket   = "One ticket you may see: answers, approvals, tasks and comments, with what you may do on it."
	descDeskOpen     = "File a request or an incident as the person you act for. Call with confirm false first: it says who will approve and writes nothing. Call with confirm true and an action_key to file."
	descDeskComment  = "Write an internal note on a ticket you work: a decision brief, a hand-off note, a draft of a public reply or a status. The requester never reads it."
)

// addDeskTools registers the tools of /mcp/desk.
func (s *Server) addDeskTools(srv *gosdk.Server, resolve resolver) {
	addDesk(s, srv, resolve, "desk_whoami", descDeskWhoami, false, s.toolDeskWhoami)
	addDesk(s, srv, resolve, "desk_list_request_types", descDeskTypes, false, s.toolDeskTypes)
	addDesk(s, srv, resolve, "desk_describe_request_type", descDeskDescribe, false, s.toolDeskDescribe)
	addDesk(s, srv, resolve, "desk_lookup_options", descDeskOptions, false, s.toolDeskOptions)
	addDesk(s, srv, resolve, "desk_search_tickets", descDeskSearch, false, s.toolDeskSearch)
	addDesk(s, srv, resolve, "desk_get_ticket", descDeskTicket, false, s.toolDeskTicket)
	addDesk(s, srv, resolve, "desk_open_ticket", descDeskOpen, true, s.toolDeskOpen)
	addDesk(s, srv, resolve, "desk_add_comment", descDeskComment, true, s.toolDeskComment)
}
