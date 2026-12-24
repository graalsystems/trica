package provider

import (
	"strings"
	"unicode"
)

// Handoff is the content of a hand-off: closed slots, filled by the server. Whatever is not
// one of these does not leave.
type Handoff struct {
	// Key is the ticket's key.
	Key string
	// Type is the label of the request type.
	Type string
	// Name and Email are the beneficiary's. A future colleague has no address yet, and has
	// an arrival date and an entity.
	Name    string
	Email   string
	Arrival string
	Entity  string
	// Fields are the answers the type shares with providers, in the order of the form.
	Fields []Slot
	// Attachments are the names of the files the person ticked.
	Attachments []string
}

// Slot is one shared answer.
type Slot struct {
	Label string
	Value string
}

// Text renders the hand-off. Only the template writes at the start of a line: a value that
// runs over several lines is indented, so that it cannot pass for another slot.
func (h Handoff) Text() string {
	var b strings.Builder
	line := func(label, value string) {
		b.WriteString(label + ": " + indent(value) + "\n")
	}
	line("Ticket", h.Key)
	line("Request", h.Type)
	who := strings.TrimSpace(oneLine(h.Name))
	if h.Email != "" {
		if who == "" {
			who = h.Email
		} else {
			who += " <" + h.Email + ">"
		}
	}
	line("For", who)
	if h.Arrival != "" {
		line("Arrives", h.Arrival)
	}
	if h.Entity != "" {
		line("Entity", oneLine(h.Entity))
	}
	if len(h.Fields) > 0 {
		b.WriteString("\n")
	}
	for _, f := range h.Fields {
		line(oneLine(f.Label), f.Value)
	}
	b.WriteString("\n")
	if len(h.Attachments) == 0 {
		line("Attachments", "none")
		return b.String()
	}
	b.WriteString("Attachments:\n")
	for _, a := range h.Attachments {
		b.WriteString("- " + oneLine(a) + "\n")
	}
	return b.String()
}

// breaks is every character a screen may show as the end of a line.
func breaks(r rune) bool {
	return r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == 0x85 || r == 0x2028 || r == 0x2029
}

func indent(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case breaks(r):
			b.WriteString("\n  ")
		case unicode.IsControl(r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if breaks(r) || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
