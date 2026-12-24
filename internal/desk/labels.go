package desk

// What a ticket names by key, in words and in every language, for whoever shows it in the
// language of its reader. The title stored with a ticket stays the English one it was filed
// with.

import (
	"context"
	"encoding/json"
)

// Labels words one ticket. The zero value knows no word: the reader is then shown the
// stored title and the keys.
type Labels struct {
	// Title is the title as the ticket was filed, in each language of its type; nil when
	// the ticket has none left or its type is not known.
	Title Text
	// bundles are where the name of a group is looked up, the first that knows it wins.
	bundles []*Bundle
}

// Group is the label of a group, nil when no definitions at hand name it.
func (l Labels) Group(name string) Text {
	for _, b := range l.bundles {
		if label := b.Groups[name].Label; len(label) > 0 {
			return label
		}
	}
	return nil
}

// ticketLabels words a ticket with the revision it was filed under. A group that revision
// does not name, one a line moved to since, is read in the set in force, when given.
func ticketLabels(ticket *Ticket, filed, current *Definitions) Labels {
	l := Labels{bundles: []*Bundle{filed.Bundle}}
	if current != nil {
		l.bundles = append(l.bundles, current.Bundle)
	}
	// An anonymised ticket has lost its title, and is given none back.
	if ticket.Title == "" {
		return l
	}
	var form map[string]any
	if len(ticket.Form) > 0 {
		// A form that cannot be read leaves the stored title.
		if err := json.Unmarshal(ticket.Form, &form); err != nil {
			return l
		}
	}
	l.Title = filed.Bundle.titleText(ticket.TypeKey, form)
	return l
}

// titleText is title in each language of the type: the type, and what was chosen.
func (b *Bundle) titleText(typeKey string, form map[string]any) Text {
	t := b.requestType(typeKey)
	if t == nil {
		return nil
	}
	var item Text
	for i := range t.Fields {
		if f := &t.Fields[i]; f.Key == t.AmountFrom {
			chosen, _ := form[f.Key].(string)
			for _, it := range b.Catalogs[f.Catalog] {
				if it.Key == chosen {
					item = it.Label
				}
			}
		}
	}
	out := Text{}
	for language, kind := range t.Title {
		word, ok := item[language]
		if !ok {
			word = item["en"]
		}
		out[language] = title(kind, word)
	}
	return out
}

// TicketLabels words the tickets of a list, in their order. Each revision is read once.
func (e *Engine) TicketLabels(ctx context.Context, tickets []Ticket) ([]Labels, error) {
	read := map[int]*Definitions{}
	out := make([]Labels, len(tickets))
	for i := range tickets {
		revision := tickets[i].DefinitionRevision
		filed := read[revision]
		if filed == nil {
			var err error
			if filed, err = e.definitionsAt(ctx, e.Store.DB.Pool, revision); err != nil {
				return nil, err
			}
			read[revision] = filed
		}
		out[i] = ticketLabels(&tickets[i], filed, nil)
	}
	return out, nil
}
