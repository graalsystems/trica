package mcp

import gosdk "github.com/modelcontextprotocol/go-sdk/mcp"

// Descriptions of the desk tools. They are part of the definitions a client approves.
const (
	descDeskWhoami   = "Who you are to the service desk: a person or a software agent, and the desk groups you are in."
	descDeskTypes    = "The request types of the service desk: those you may file as a person, those software agents may work for an agent."
	descDeskDescribe = "The form of one request type: its fields, what they accept and the options of the short choice fields."
	descDeskOptions  = "The options of a choice field of a request type, with their prices, filtered and paginated."
	descDeskSearch   = "The tickets you may see, newest first, with what you may do on each."
	descDeskTicket   = "One ticket you may see: answers, approvals, tasks and comments, with what you may do on it."
)

// addDeskTools registers the tools of /mcp/desk.
func (s *Server) addDeskTools(srv *gosdk.Server, resolve resolver) {
	addDesk(s, srv, resolve, "desk_whoami", descDeskWhoami, false, s.toolDeskWhoami)
	addDesk(s, srv, resolve, "desk_list_request_types", descDeskTypes, false, s.toolDeskTypes)
	addDesk(s, srv, resolve, "desk_describe_request_type", descDeskDescribe, false, s.toolDeskDescribe)
	addDesk(s, srv, resolve, "desk_lookup_options", descDeskOptions, false, s.toolDeskOptions)
	addDesk(s, srv, resolve, "desk_search_tickets", descDeskSearch, false, s.toolDeskSearch)
	addDesk(s, srv, resolve, "desk_get_ticket", descDeskTicket, false, s.toolDeskTicket)
}
