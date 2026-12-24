package api_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
)

// deskAdmin registers a signed-in desk administrator.
func (e *deskEnv) deskAdmin(name string) string {
	return e.person(name, func(_ *auth.Principal, g *api.Grant) {
		g.Actions = []string{api.ActionDeskUse, api.ActionDeskAdmin}
	})
}

func deskTaskOf(t *testing.T, ticket api.DeskTicket, key string) api.DeskTask {
	t.Helper()
	i := slices.IndexFunc(ticket.Tasks, func(k api.DeskTask) bool { return k.Key == key })
	if i < 0 {
		t.Fatalf("no task %s: %+v", key, ticket.Tasks)
	}
	return ticket.Tasks[i]
}

// filed files a screen and returns it.
func (e *deskEnv) filed(token string) api.DeskTicket {
	e.t.Helper()
	var ticket api.DeskTicket
	e.call("POST", "/tickets", token, screenBody("CANARY-old"), 201, &ticket)
	return ticket
}

// decide approves the first line of a ticket.
func (e *deskEnv) decide(token string, ticket api.DeskTicket) {
	e.t.Helper()
	e.call("POST", "/tickets/"+ticket.ID+"/approvals/"+ticket.Approvals[0].ID+"/decision", token, `{"verdict":"approve"}`, 200, nil)
}

func TestDeskHandlingOverREST(t *testing.T) {
	e := newDeskEnv(t)
	some, buyer, office, stranger := e.person("some.one"), e.person("buyer.one"), e.person("admin.one"), e.person("nobody.else")
	bot := e.person("token", func(p *auth.Principal, g *api.Grant) {
		p.Email, p.Interactive, g.Principal.Interactive = "admin.one@example.com", false, false
	})

	ticket := e.filed(some)
	e.decide(buyer, ticket)
	path := "/tickets/" + ticket.Key

	var seen, mine api.DeskTicket
	e.call("GET", path, office, "", 200, &seen)
	e.call("GET", path, some, "", 200, &mine)
	order, purchase := deskTaskOf(t, seen, "provider-order"), deskTaskOf(t, seen, "record-purchase")
	if !slices.Equal(order.Allowed, []string{"complete", "send"}) || !slices.Equal(purchase.Allowed, []string{"complete"}) ||
		len(deskTaskOf(t, mine, "provider-order").Allowed) != 0 {
		t.Errorf("allowed on tasks: %+v %+v", seen.Tasks, mine.Tasks)
	}
	if !slices.Contains(seen.Blocked, api.DeskBlocked{Action: "resolve", Reason: "tasks-pending"}) {
		t.Errorf("blocked: %+v", seen.Blocked)
	}

	var queue api.DeskQueue
	e.call("GET", "/tasks", office, "", 200, &queue)
	if len(queue.Items) != 4 || queue.Items[0].Ticket.Key != ticket.Key || queue.Items[0].Task.Key != "record-purchase" {
		t.Fatalf("queue: %+v", queue)
	}
	e.call("GET", "/tasks", some, "", 200, &queue)
	if len(queue.Items) != 0 {
		t.Errorf("the requester's queue: %+v", queue)
	}

	task := path + "/tasks/" + order.ID
	var h api.DeskHandoff
	e.call("GET", task+"/handoff", office, "", 200, &h)
	if h.Provider != "it-provider" || h.Automatic || h.Reference != ticket.Key+"/2" || h.Digest == "" ||
		!strings.Contains(h.Body, "Screen") || strings.Contains(h.Body, "CANARY") || h.NewTicketURL == "" {
		t.Errorf("handoff: %+v", h)
	}
	e.refused("GET", task+"/handoff", some, "", 403, "not-allowed")
	e.refused("GET", task+"/handoff", stranger, "", 404, "not-found")
	e.refused("GET", path+"/tasks/"+purchase.ID+"/handoff", office, "", 404, "not-found")
	e.refused("GET", path+"/tasks/nothing/handoff", office, "", 400, "invalid-request")

	send := `{"digest":"` + h.Digest + `"}`
	e.refused("POST", task+"/send", bot, send, 403, "human-only")
	e.refused("POST", task+"/send", office, `{"digest":"sha256:0"}`, 409, "handoff-changed")
	var sent api.DeskTicket
	e.call("POST", task+"/send", office, send, 200, &sent)
	if k := deskTaskOf(t, sent, "provider-order"); k.State != "waiting_external" || k.HandoffText != h.Body ||
		!slices.Equal(k.Allowed, []string{"complete", "set_reference"}) {
		t.Errorf("sent: %+v", k)
	}
	e.refused("POST", task+"/send", office, send, 409, "invalid-transition")

	e.refused("PUT", task+"/reference", office, `{"reference":"not a number"}`, 422, "invalid-form")
	e.refused("PUT", task+"/reference", some, `{"reference":"123"}`, 403, "not-allowed")
	e.call("PUT", task+"/reference", office, `{"reference":"123"}`, 200, &sent)
	if k := deskTaskOf(t, sent, "provider-order"); k.ExternalRef != "123" || !strings.HasSuffix(k.ExternalURL, "/123") {
		t.Errorf("referenced: %+v", k)
	}
	mine = api.DeskTicket{}
	e.call("GET", path, some, "", 200, &mine)
	if k := deskTaskOf(t, mine, "provider-order"); k.HandoffText != "" || k.ExternalURL != "" || k.ExternalRef != "123" {
		t.Errorf("the requester reads %+v", k)
	}

	e.refused("POST", path+"/resolve", office, `{}`, 409, "tasks-pending")
	e.refused("POST", path+"/reopen", some, `{}`, 409, "invalid-transition")
	e.refused("POST", task+"/complete", some, `{}`, 403, "not-allowed")
	var done api.DeskTicket
	for _, k := range sent.Tasks {
		e.call("POST", path+"/tasks/"+k.ID+"/complete", office, `{"note":"CANARY-note"}`, 200, &done)
	}
	if done.State != "resolved" || !slices.Contains(done.Allowed, "reopen") {
		t.Fatalf("done: %s %v", done.State, done.Allowed)
	}
	e.refused("POST", task+"/complete", office, `{}`, 409, "invalid-transition")

	// Reopened within the window by its requester, resolved again by who works it.
	e.refused("POST", path+"/reopen", stranger, `{}`, 404, "not-found")
	e.refused("POST", path+"/reopen", buyer, `{}`, 403, "not-allowed")
	var again api.DeskTicket
	e.call("POST", path+"/reopen", some, `{"comment":"CANARY-comment"}`, 200, &again)
	if again.State != "in_progress" || len(again.Comments) != 1 {
		t.Errorf("reopened: %+v", again)
	}
	e.refused("POST", path+"/resolve", some, `{}`, 403, "not-allowed")
	e.call("GET", path, office, "", 200, &seen)
	if !slices.Contains(seen.Allowed, "resolve") {
		t.Errorf("allowed: %v", seen.Allowed)
	}
	e.call("POST", path+"/resolve", office, `{}`, 200, &again)
	if again.State != "resolved" {
		t.Errorf("resolved again: %s", again.State)
	}

	// Eight days later it stays resolved.
	if _, err := e.st.Pool.Exec(context.Background(),
		`UPDATE desk_tickets SET resolved_at = now() - interval '8 days' WHERE id = $1`, ticket.ID); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", path+"/reopen", some, `{}`, 409, "reopen-window-closed")
	e.call("GET", path, some, "", 200, &mine)
	if !slices.Contains(mine.Blocked, api.DeskBlocked{Action: "reopen", Reason: "reopen-window-closed"}) {
		t.Errorf("blocked: %+v", mine.Blocked)
	}
	for _, a := range e.aud.Entries() {
		if s := jsonString(t, a.Details); strings.Contains(s, "CANARY") {
			t.Errorf("audit holds text: %s %s", a.Action, s)
		}
	}
}

func TestDeskReassignOverREST(t *testing.T) {
	e := newDeskEnv(t)
	some, buyer, root := e.person("some.one"), e.person("buyer.one"), e.deskAdmin("root")
	ticket := e.filed(some)
	line := "/admin/tickets/" + ticket.ID + "/approvals/" + ticket.Approvals[0].ID + "/reassign"
	body := `{"group":"direction","reason":"CANARY-reason"}`

	wantProblem(t, e.do("POST", "/api/v1/desk"+line, buyer, body), 403, "forbidden")
	machine := e.person("machine", func(p *auth.Principal, g *api.Grant) {
		p.Email, p.Interactive, g.Principal.Interactive = "root@example.com", false, false
		g.Actions = []string{api.ActionDeskUse, api.ActionDeskAdmin}
	})
	e.refused("POST", line, machine, body, 403, "human-only")
	e.refused("POST", line, root, `{"group":"nobody","reason":"x"}`, 422, "invalid-form")
	e.refused("POST", line, root, `{"group":"purchasing-under-500","reason":"x"}`, 422, "invalid-form")
	e.refused("POST", line, root, `{"group":"direction","reason":" "}`, 422, "invalid-form")
	// An administrator moves no line of their own ticket.
	own := e.deskAdmin("some.one")
	e.refused("POST", line, own, body, 403, "not-eligible")
	some = e.person("some.one")

	var moved api.DeskTicket
	e.call("POST", line, root, body, 200, &moved)
	if a := moved.Approvals[0]; a.Group != "direction" || a.Holder != "direction" || a.State != "requested" {
		t.Fatalf("moved: %+v", a)
	}
	if len(moved.Comments) != 1 || moved.Comments[0].Visibility != "internal" || moved.Comments[0].Body != "CANARY-reason" {
		t.Errorf("reason: %+v", moved.Comments)
	}
	var mine api.DeskTicket
	e.call("GET", "/tickets/"+ticket.ID, some, "", 200, &mine)
	if len(mine.Comments) != 0 {
		t.Errorf("the requester reads the reason: %+v", mine.Comments)
	}
	decision := "/tickets/" + ticket.ID + "/approvals/" + ticket.Approvals[0].ID + "/decision"
	e.refused("POST", decision, buyer, `{"verdict":"approve"}`, 404, "not-found")
	e.decide(e.person("chief"), moved)
	e.refused("POST", line, root, `{"group":"purchasing","reason":"x"}`, 409, "already-decided")
	var held int
	if err := e.st.Pool.QueryRow(context.Background(), `SELECT count(*) FROM desk_events WHERE data::text ILIKE '%canary%'`).Scan(&held); err != nil || held != 0 {
		t.Errorf("desk_events holds text: %d %v", held, err)
	}
}

func TestDeskDefinitionsOverREST(t *testing.T) {
	e := newDeskEnv(t)
	root := e.deskAdmin("root")
	wantProblem(t, e.do("GET", "/api/v1/desk/admin/definitions", e.person("buyer.one"), nil), 403, "forbidden")

	var d api.DeskDefinitions
	e.call("GET", "/admin/definitions", root, "", 200, &d)
	if d.Active == nil || d.Active.Revision != 1 || d.Directory.State != "in_force" || len(d.Active.Types) != 4 ||
		len(d.Active.Groups) != 6 || d.Active.Groups[0].Name != "direction" || d.Active.Groups[0].People != 2 {
		t.Fatalf("definitions: %+v", d)
	}
	var reload api.DeskReload
	e.call("POST", "/admin/definitions/reload", root, "", 200, &reload)
	if reload.Activated || reload.Revision != 1 {
		t.Errorf("reload of the same: %+v", reload)
	}

	groups := filepath.Join(e.dir, "groups.yaml")
	raw, err := os.ReadFile(groups)
	if err != nil {
		t.Fatal(err)
	}
	edit := func(old, new string) {
		t.Helper()
		raw = []byte(strings.Replace(string(raw), old, new, 1))
		if err := os.WriteFile(groups, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	edit("chief@example.com", "boss@example.com")
	e.call("GET", "/admin/definitions", root, "", 200, &d)
	if d.Directory.State != "refused" || d.Directory.Reason != "conflict" {
		t.Errorf("unraised revision: %+v", d.Directory)
	}
	e.refused("POST", "/admin/definitions/reload", root, "", 422, "definitions-refused")

	edit("revision: 1", "revision: 2")
	d = api.DeskDefinitions{}
	e.call("GET", "/admin/definitions", root, "", 200, &d)
	if d.Directory.State != "pending" || d.Directory.Revision != 2 || d.Active.Revision != 1 {
		t.Errorf("pending: %+v", d)
	}
	machine := e.person("machine", func(p *auth.Principal, g *api.Grant) {
		p.Email, p.Interactive, g.Principal.Interactive = "", false, false
		g.Actions = []string{api.ActionDeskUse, api.ActionDeskAdmin}
	})
	e.refused("POST", "/admin/definitions/reload", machine, "", 403, "human-only")
	e.call("POST", "/admin/definitions/reload", root, "", 200, &reload)
	if !reload.Activated || reload.Revision != 2 || reload.PreviousRevision != 1 || !slices.Equal(reload.GroupsChanged, []string{"direction"}) {
		t.Errorf("reload: %+v", reload)
	}
	edit("groups:", "nonsense:")
	d = api.DeskDefinitions{}
	e.call("GET", "/admin/definitions", root, "", 200, &d)
	if d.Directory.State != "refused" || d.Directory.Reason != "invalid" || d.Directory.Detail == "" {
		t.Errorf("invalid: %+v", d.Directory)
	}
}
