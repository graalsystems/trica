package desk

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlan(t *testing.T) {
	b, _, err := ReadPath("../../docs/examples/desk")
	if err != nil {
		t.Fatal(err)
	}
	line := func(p *Plan) (out []string) {
		for _, a := range p.Approvals {
			out = append(out, a.Holder+": "+strings.Join(a.Deciders, " "))
		}
		return out
	}
	tasks := func(p *Plan) (out []string) {
		for _, task := range p.Tasks {
			out = append(out, task.Key)
		}
		return out
	}

	// The buyer asks for something small: of the line's group, only the other may decide.
	p, err := b.Plan("standard-hardware", "buyer.one@example.com", "Admin.One@example.com",
		map[string]string{"item": "screen", "reason": "change", "entity": "abroad", "old_device": "x"})
	if err != nil {
		t.Fatal(err)
	}
	// Both of the small purchases group are set aside: the first fallback decides.
	if got := line(p); !reflect.DeepEqual(got, []string{"purchasing: buyer.two@example.com"}) || *p.Amount != 30000 || p.Currency != "EUR" {
		t.Errorf("approvals %v, amount %v %s", got, p.Amount, p.Currency)
	}
	if got := tasks(p); !reflect.DeepEqual(got, []string{"record-purchase", "local-purchase", "return-old-device", "confirm-delivery"}) {
		t.Errorf("tasks %v", got)
	}

	// A tag opens a second stage, listed after the first whatever the order of the lines.
	p, err = b.Plan("software-licence", "new@example.com", "new@example.com", map[string]string{"product": "assistant-premium", "entity": "fr"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Approvals) != 2 || p.Approvals[0].Stage != 1 || p.Approvals[1].Holder != "technical-direction" {
		t.Errorf("approvals %v", line(p))
	}
	p, err = b.Plan("other-purchase", "new@example.com", "new@example.com", map[string]string{"estimate": "90000"})
	if err != nil {
		t.Fatal(err)
	}
	if *p.Amount != 90000 || p.Currency != "EUR" || len(p.Approvals) != 2 {
		t.Errorf("an estimate: %v %v", p.Amount, line(p))
	}

	for name, c := range map[string]struct {
		typeKey, requester, filer string
		answers                   map[string]string
		want                      string
	}{
		"unknown type":    {"nothing", "a@example.com", "a@example.com", nil, "unknown type"},
		"not a filer":     {"standard-hardware", "a@example.com", "b@example.com", nil, "may not file"},
		"required":        {"standard-hardware", "a@example.com", "a@example.com", nil, `field "item" is required`},
		"not a choice":    {"standard-hardware", "a@example.com", "a@example.com", map[string]string{"item": "car"}, "not one of its choices"},
		"unknown field":   {"equipment-incident", "a@example.com", "a@example.com", map[string]string{"equipment": "screen", "colour": "red"}, `no field "colour"`},
		"not an amount":   {"other-purchase", "a@example.com", "a@example.com", map[string]string{"estimate": "12.50"}, "not a whole number"},
		"negative amount": {"other-purchase", "a@example.com", "a@example.com", map[string]string{"estimate": "-1"}, "not a whole number"},
	} {
		if _, err := b.Plan(c.typeKey, c.requester, c.filer, c.answers); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestPlanReadsEveryKind(t *testing.T) {
	b := &Bundle{}
	for kind, c := range map[string]struct {
		text string
		want any
	}{
		"multi_choice": {"a,b", []string{"a", "b"}},
		"number":       {"-3", int64(-3)},
		"boolean":      {"false", false},
		"date":         {"2030-01-02", "2030-01-02"},
		"text":         {"hello", "hello"},
	} {
		f := &Field{Kind: kind, Options: []Option{{Key: "a"}, {Key: "b"}}}
		got, _, err := b.answer(f, c.text)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %#v %v", kind, got, err)
		}
	}
	for kind, text := range map[string]string{"multi_choice": "a,z", "boolean": "yes", "date": "tomorrow", "number": "1e3"} {
		if _, _, err := b.answer(&Field{Kind: kind, Options: []Option{{Key: "a"}}}, text); err == nil {
			t.Errorf("%s read %q", kind, text)
		}
	}
}
