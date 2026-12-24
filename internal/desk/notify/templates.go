package notify

import (
	"bytes"
	"embed"
	"fmt"
	"strings"
	"text/template"
)

// The mails the desk sends. The list is closed: every language has each of them.
const (
	ApprovalRequested    = "approval_requested"
	ApprovalReminder     = "approval_reminder"
	ApprovalBlocked      = "approval_blocked"
	TaskOpen             = "task_open"
	TaskReminder         = "task_reminder"
	TicketResolved       = "ticket_resolved"
	TicketRejected       = "ticket_rejected"
	DefinitionsActivated = "definitions_activated"
	WebhookRefused       = "webhook_refused"
)

// Data is all a mail may say. It has no field for the text of a ticket, on purpose.
type Data struct {
	// Key of the ticket, empty for a mail about the definitions.
	Key string
	// Type is the label of the request type, from the definitions.
	Type string
	Link string
	// Revision and Groups are those of an activation: names from the definitions.
	Revision int
	Groups   []string
	// Destination and Status are those of a webhook a receiver refuses.
	Destination string
	Status      int
}

//go:embed templates/*.tmpl
var files embed.FS

var languages = []string{"en", "fr"}

// Languages lists the languages a mail can be written in.
func Languages() []string { return languages }

var sets = func() map[string]*template.Template {
	out := map[string]*template.Template{}
	for _, l := range languages {
		out[l] = template.Must(template.New(l).Funcs(template.FuncMap{"join": strings.Join}).
			ParseFS(files, "templates/"+l+".tmpl"))
	}
	return out
}()

// Label picks the label of the first of the languages that has one, else English.
func Label(text map[string]string, locale string) string {
	if v := text[locale]; v != "" {
		return v
	}
	return text["en"]
}

// Compose words a mail: the subject in the first language, the body in each, one after the
// other. types gives the label of the request type by language.
func Compose(locales []string, name string, d Data, types map[string]string) (subject, body string, err error) {
	if len(locales) == 0 {
		locales = []string{"en"}
	}
	var bodies []string
	for i, l := range locales {
		set, ok := sets[l]
		if !ok {
			return "", "", fmt.Errorf("notify: no language %q", l)
		}
		d.Type = Label(types, l)
		render := func(part string) (string, error) {
			var b bytes.Buffer
			err := set.ExecuteTemplate(&b, name+"."+part, d)
			return strings.TrimSpace(b.String()), err
		}
		if i == 0 {
			if subject, err = render("subject"); err != nil {
				return "", "", err
			}
		}
		text, err := render("body")
		if err != nil {
			return "", "", err
		}
		bodies = append(bodies, text)
	}
	return subject, strings.Join(bodies, "\n\n----\n\n") + "\n", nil
}
