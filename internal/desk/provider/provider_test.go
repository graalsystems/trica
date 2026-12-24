package provider_test

import (
	"context"
	"errors"
	"testing"

	"github.com/graalsystems/trica/internal/desk/provider"
)

var _ provider.Port = provider.Manual{}

func TestHandoffText(t *testing.T) {
	got := provider.Handoff{
		Key: "REQ-000012", Type: "Standard hardware", Name: "Some One", Email: "some.one@example.com",
		Fields:      []provider.Slot{{Label: "Model", Value: "Laptop A"}, {Label: "Note", Value: "one\ntwo"}},
		Attachments: []string{"quote.pdf", "plan.png"},
	}.Text()
	const want = `Ticket: REQ-000012
Request: Standard hardware
For: Some One <some.one@example.com>

Model: Laptop A
Note: one
  two

Attachments:
- quote.pdf
- plan.png
`
	if got != want {
		t.Errorf("got:\n%s", got)
	}
}

// Nothing a person wrote starts a line: a value cannot pass for a slot of the template.
func TestHandoffTextCannotBeForged(t *testing.T) {
	const forged = "a\nTicket: REQ-999999\u2028For: else\u2029x\u0085y\vz\fw\rv\x00!"
	got := provider.Handoff{
		Key: "REQ-000013", Type: "T", Name: "N\nFor: x", Arrival: "2030-01-01", Entity: "e\u2028Ticket: 1",
		Fields:      []provider.Slot{{Label: "L\nTicket", Value: forged}},
		Attachments: []string{"a\nTicket: 2"},
	}.Text()
	const want = "Ticket: REQ-000013\nRequest: T\nFor: N For: x\nArrives: 2030-01-01\nEntity: e Ticket: 1\n\n" +
		"L Ticket: a\n  Ticket: REQ-999999\n  For: else\n  x\n  y\n  z\n  w\n  v !\n\nAttachments:\n- a Ticket: 2\n"
	if got != want {
		t.Errorf("got %q", got)
	}
}

func TestHandoffWithoutAName(t *testing.T) {
	got := provider.Handoff{Key: "K", Type: "T", Email: "some.one@example.com"}.Text()
	if got != "Ticket: K\nRequest: T\nFor: some.one@example.com\n\nAttachments: none\n" {
		t.Errorf("got %q", got)
	}
}

func TestDigestTellsRequestsApart(t *testing.T) {
	r := provider.Request{Reference: "a", Title: "b", Body: "c"}
	for _, other := range []provider.Request{{Reference: "x", Title: "b", Body: "c"}, {Reference: "a", Title: "x", Body: "c"},
		{Reference: "a", Title: "b", Body: "x"}} {
		if r.Digest() == other.Digest() {
			t.Errorf("%+v", other)
		}
	}
}

func TestManual(t *testing.T) {
	m := provider.Manual{LinkTemplate: "https://provider.example/t?id={ref}", RefPattern: "[0-9#/]{1,9}|A-[0-9]+"}
	if m.Automatic() {
		t.Error("automatic")
	}
	if _, err := m.Deliver(context.Background(), provider.Request{}); !errors.Is(err, provider.ErrManual) {
		t.Error(err)
	}
	got, err := m.Accept("#12/3")
	if err != nil || got.Reference != "#12/3" || got.URL != "https://provider.example/t?id=%2312%2F3" {
		t.Error(got, err)
	}
	// The pattern is that of a whole reference.
	for _, bad := range []string{"", "12a", "x12", "A-1x", "1234567890"} {
		if _, err := m.Accept(bad); !errors.Is(err, provider.ErrReference) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// Whatever the pattern, a reference is no sentence and no address.
	for _, bad := range []string{"", "one two", "a@example.com", "1\n2", "-1"} {
		if _, err := (provider.Manual{RefPattern: "(?s).*"}).Accept(bad); !errors.Is(err, provider.ErrReference) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if got, err := (provider.Manual{}).Accept("T-1"); err != nil || got.URL != "" {
		t.Error(got, err)
	}
}
