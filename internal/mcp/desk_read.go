package mcp

import "errors"

var errNotServed = errors.New("not served yet")

func (s *Server) toolDeskWhoami(*tc, deskNoArgs) (deskWhoami, error) {
	return deskWhoami{}, errNotServed
}

func (s *Server) toolDeskTypes(*tc, deskNoArgs) (deskTypes, error) { return deskTypes{}, errNotServed }

func (s *Server) toolDeskDescribe(*tc, deskTypeArgs) (deskTypeDetail, error) {
	return deskTypeDetail{}, errNotServed
}

func (s *Server) toolDeskOptions(*tc, deskOptionsArgs) (deskOptions, error) {
	return deskOptions{}, errNotServed
}

func (s *Server) toolDeskSearch(*tc, deskSearchArgs) (deskSearch, error) {
	return deskSearch{}, errNotServed
}

func (s *Server) toolDeskTicket(*tc, deskTicketArgs) (deskTicket, error) {
	return deskTicket{}, errNotServed
}
