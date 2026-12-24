package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/desk"
)

// A ticket with more to say than an answer holds loses its oldest comments, and says how
// many.
func TestDeskTicketIsBounded(t *testing.T) {
	d := &desk.Details{Ticket: &desk.Ticket{}}
	for range 60 {
		d.Comments = append(d.Comments, desk.Comment{Body: strings.Repeat("é", 5000), AuthorKind: "token"})
	}
	got := boundedTicket(d, desk.Viewer{})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > maxDeskAnswer || len(got.Comments) == 0 || len(got.Comments)+got.CommentsOmitted != 60 {
		t.Fatalf("%d bytes, %d comments, %d omitted", len(raw), len(got.Comments), got.CommentsOmitted)
	}
	if body := got.Comments[0].Body; !body.Truncated || !body.Untrusted || body.AuthorKind != "agent" {
		t.Errorf("%+v", body.Truncated)
	}
}
