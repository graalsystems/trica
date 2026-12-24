package mcp

func (s *Server) toolDeskOpen(*tc, deskOpenArgs) (deskOpened, error) {
	return deskOpened{}, errNotServed
}

func (s *Server) toolDeskComment(*tc, deskCommentArgs) (deskNoted, error) {
	return deskNoted{}, errNotServed
}
