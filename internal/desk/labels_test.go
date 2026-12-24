package desk

import (
	"reflect"
	"testing"
)

func TestTicketLabels(t *testing.T) {
	filed := &Definitions{Bundle: &Bundle{
		Groups: map[string]Group{"buyers": {Label: Text{"en": "Purchasing", "fr": "Achats"}, Members: []string{"a@example.com"}}},
		Catalogs: map[string][]Item{"hardware": {
			{Key: "screen", Label: Text{"en": "Screen", "fr": "Écran"}},
			{Key: "dock", Label: Text{"en": "Dock"}},
		}},
		Types: []RequestType{
			{Key: "hardware", Title: Text{"en": "Hardware", "fr": "Matériel"}, AmountFrom: "item",
				Fields: []Field{{Key: "item", Kind: "choice", Catalog: "hardware"}}},
			{Key: "other", Title: Text{"en": "Other purchase", "fr": "Autre achat"}},
		},
	}}
	current := &Definitions{Bundle: &Bundle{Groups: map[string]Group{
		"buyers": {Label: Text{"en": "Renamed since"}},
		"board":  {Label: Text{"en": "Board"}},
	}}}

	for name, c := range map[string]struct {
		ticket Ticket
		title  Text
	}{
		"the type and what was chosen": {Ticket{TypeKey: "hardware", Title: "Hardware: Screen", Form: []byte(`{"item":"screen"}`)},
			Text{"en": "Hardware: Screen", "fr": "Matériel: Écran"}},
		"a choice without a word in a language": {Ticket{TypeKey: "hardware", Title: "Hardware: Dock", Form: []byte(`{"item":"dock"}`)},
			Text{"en": "Hardware: Dock", "fr": "Matériel: Dock"}},
		"the type alone":             {Ticket{TypeKey: "other", Title: "Other purchase"}, Text{"en": "Other purchase", "fr": "Autre achat"}},
		"a type nobody knows":        {Ticket{TypeKey: "gone", Title: "Gone"}, nil},
		"an anonymised ticket":       {Ticket{TypeKey: "other"}, nil},
		"a form that cannot be read": {Ticket{TypeKey: "other", Title: "Other purchase", Form: []byte(`[`)}, nil},
	} {
		if got := ticketLabels(&c.ticket, filed, current).Title; !reflect.DeepEqual(got, c.title) {
			t.Errorf("%s: %v, want %v", name, got, c.title)
		}
	}

	words := ticketLabels(&Ticket{}, filed, current)
	for group, want := range map[string]Text{
		"buyers": {"en": "Purchasing", "fr": "Achats"}, // the revision it was filed under
		"board":  {"en": "Board"},                      // a line moved to a newer group
		"gone":   nil,
		"":       nil,
	} {
		if got := words.Group(group); !reflect.DeepEqual(got, want) {
			t.Errorf("group %q: %v, want %v", group, got, want)
		}
	}
	if got := (Labels{}).Group("buyers"); got != nil {
		t.Errorf("no definitions: %v", got)
	}
}
