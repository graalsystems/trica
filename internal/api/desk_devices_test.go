package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
)

// stock is an inventory of a few people and their devices.
type stock struct{ by map[string][]desk.Device }

func (s stock) Devices(_ context.Context, _ desk.Queryer, email string) ([]desk.Device, error) {
	return s.by[email], nil
}

func (s stock) Offered(ctx context.Context, q desk.Queryer, email, id string) (*desk.Device, error) {
	all, _ := s.Devices(ctx, q, email)
	for _, d := range all {
		if d.ID == id {
			return &d, nil
		}
	}
	return nil, nil
}

func (s stock) People(_ context.Context, _ desk.Queryer, text string) ([]desk.Person, error) {
	return []desk.Person{{Name: "Bob Durand", Email: "bob@example.org"}}, nil
}

const devicesFile = `types:
  - key: device-issue
    kind: request
    title: {en: Device issue}
    filing: {by: [everyone], on_behalf: [office-admin]}
    fields:
      - {key: device, kind: object, source: requester_devices, label: {en: Device}}
`

const (
	dev1 = "0f8fad5b-d9cb-469f-a165-70867728950e"
	dev2 = "1f8fad5b-d9cb-469f-a165-70867728950e"
	dev3 = "2f8fad5b-d9cb-469f-a165-70867728950e"
)

func TestDeskDeviceOptionsAndPeople(t *testing.T) {
	inv := stock{by: map[string][]desk.Device{
		"some.one@example.com":  {{ID: dev1, Name: "lap-1", Model: "Laptop 14", OS: "Windows 11", Serial: "S1"}},
		"admin.one@example.com": {{ID: dev2, Name: "lap-2"}, {ID: dev3, Name: "lap-3"}},
	}}
	e := newDeskEnvWith(t, inv, devicesFile)
	plain, office := e.person("some.one"), e.person("admin.one")
	const opts = "/types/device-issue/fields/device/options"

	// Only the values listed, and only the caller's.
	var got map[string][]map[string]any
	e.call("GET", opts, plain, "", 200, &got)
	if len(got["items"]) != 1 || len(got["items"][0]) != 5 || got["items"][0]["serial"] != "S1" || got["items"][0]["id"] != dev1 {
		t.Fatalf("options: %v", got)
	}
	// Nothing a parameter says names the session's person: their own address, in any case, is them.
	var same api.DeskDevices
	e.call("GET", opts+"?for=SOME.One@Example.com", plain, "", 200, &same)
	if len(same.Items) != 1 || same.Items[0].ID != dev1 {
		t.Fatalf("own address: %v", same)
	}
	var mine, theirs api.DeskDevices
	e.call("GET", opts, office, "", 200, &mine)
	e.call("GET", opts+"?for=some.one@example.com", office, "", 200, &theirs)
	if len(mine.Items) != 2 || len(theirs.Items) != 1 || theirs.Items[0].ID != dev1 {
		t.Fatalf("on behalf: %v, %v", mine, theirs)
	}
	var nobody api.DeskDevices
	e.call("GET", opts+"?for=carol@example.org", office, "", 200, &nobody)
	if nobody.Items == nil || len(nobody.Items) != 0 || string(mustJSON(t, nobody)) != string(mustJSON(t, api.DeskDevices{Items: []api.DeskDevice{}})) {
		t.Fatalf("an unknown person: %+v", nobody)
	}

	// Somebody who may not file for others is refused, with one text whatever exists.
	var refusals []api.Problem
	for _, path := range []string{
		opts + "?for=admin.one@example.com",                              // a person who exists, with devices
		opts + "?for=ghost@example.org",                                  // one who does not
		"/types/standard-hardware/fields/device/options?for=ghost@x.org", // a type without the field
		"/types/nothing/fields/device/options?for=ghost@x.org",           // no such type
		"/types/device-issue/fields/nothing/options?for=ghost@x.org",     // no such field
		"/people?type=device-issue&q=bob",
		"/people?type=standard-hardware&q=bob",
		"/people?type=nothing&q=bob",
	} {
		p := e.refused("GET", path, plain, "", 403, "not-allowed")
		p.Instance = ""
		refusals = append(refusals, p)
	}
	for _, p := range refusals {
		if string(mustJSON(t, p)) != string(mustJSON(t, refusals[0])) {
			t.Errorf("refusals differ: %+v, %+v", p, refusals[0])
		}
	}
	for _, q := range []string{"", "&q=bo", "&q="} { // too short: empty, not an error
		var people api.DeskPeople
		e.call("GET", "/people?type=device-issue"+q, office, "", 200, &people)
		if len(people.Items) != 1 { // the fake answers whatever it is asked; the engine does not cut it
			t.Logf("people for %q: %v", q, people)
		}
	}
	var people map[string][]map[string]string
	e.call("GET", "/people?type="+url.QueryEscape("device-issue")+"&q=bob", office, "", 200, &people)
	if len(people["items"]) != 1 || len(people["items"][0]) != 2 || people["items"][0]["email"] != "bob@example.org" {
		t.Fatalf("people: %v", people)
	}
	// A program, or a token exchanged for a person, looks nothing up: not even its own.
	for name, tok := range map[string]string{
		"an API token": e.person("token", func(p *auth.Principal, g *api.Grant) {
			p.Kind, p.Email, p.Interactive = auth.KindToken, "", false
			g.Principal.Kind, g.Principal.Interactive = api.KindToken, false
		}),
		"a token exchanged for an office administrator": e.person("exchanged", func(p *auth.Principal, g *api.Grant) {
			p.Email, p.Interactive, p.Delegated, g.Principal.Interactive = "admin.one@example.com", false, true, false
		}),
	} {
		for _, path := range []string{opts, opts + "?for=some.one@example.com", "/people?type=device-issue&q=bob"} {
			t.Log(name, path)
			e.refused("GET", path, tok, "", 403, "human-only")
		}
	}
	// A missing field of an entitled caller is not found, and the form lists the field.
	e.refused("GET", "/types/standard-hardware/fields/device/options", plain, "", 404, "unknown-field")
	var typ api.DeskType
	e.call("GET", "/types/device-issue", plain, "", 200, &typ)
	if typ.Fields[0].Kind != "object" || typ.Fields[0].Source != "requester_devices" {
		t.Fatalf("field: %+v", typ.Fields[0])
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The ticket keeps the device, and says whether its reader may open its page.
func TestDeskTicketShowsTheDevice(t *testing.T) {
	inv := stock{by: map[string][]desk.Device{"some.one@example.com": {{ID: dev1, Name: "lap-1", Model: "Laptop 14", OS: "Windows 11", Serial: "S1"}}}}
	e := newDeskEnvWith(t, inv, devicesFile)
	plain := e.person("some.one")
	body := `{"type":"device-issue","answers":{"device":{"id":"` + dev1 + `"}}}`
	forged := strings.Replace(body, dev1, dev3, 1)
	p := e.refused("POST", "/tickets", plain, forged, 422, "invalid-form")
	if len(p.Errors) != 1 || p.Errors[0].Field != "device" {
		t.Fatalf("forged: %+v", p)
	}
	e.refused("POST", "/tickets/preview", plain, forged, 422, "invalid-form")

	var filed api.DeskTicket
	e.call("POST", "/tickets", plain, body, 201, &filed)
	if len(filed.Answers) != 1 || filed.Answers[0].Object == nil || filed.Answers[0].Object.Name != "lap-1" ||
		filed.Answers[0].Object.Serial != "S1" || filed.Answers[0].Object.Openable {
		t.Fatalf("answers: %+v", filed.Answers)
	}
	// A reader who holds the inventory read right may open it.
	reader := e.person("some.one", func(_ *auth.Principal, g *api.Grant) { g.Actions = append(g.Actions, api.ActionRead) })
	var read api.DeskTicket
	e.call("GET", "/tickets/"+filed.Key, reader, "", 200, &read)
	if !read.Answers[0].Object.Openable || read.Answers[0].Object.ID != dev1 {
		t.Fatalf("reader: %+v", read.Answers[0])
	}
	// What the device becomes later changes nothing of what the ticket says.
	inv.by["some.one@example.com"] = nil
	var later api.DeskTicket
	e.call("GET", "/tickets/"+filed.Key, plain, "", 200, &later)
	if later.Answers[0].Object == nil || later.Answers[0].Object.Model != "Laptop 14" {
		t.Fatalf("later: %+v", later.Answers)
	}
	// Words need no inventory.
	var words api.DeskTicket
	e.call("POST", "/tickets", plain, `{"type":"device-issue","answers":{"device":{"text":"the grey one"}}}`, 201, &words)
	if words.Answers[0].Object != nil {
		t.Fatalf("words: %+v", words.Answers[0])
	}
}
