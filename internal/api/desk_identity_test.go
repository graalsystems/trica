package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
)

// account registers a signed-in person whose subject is not the one their address had.
func (e *deskEnv) account(subject, name string) string {
	return e.person(subject, func(p *auth.Principal, g *api.Grant) {
		p.Email, p.Name, g.Principal.Email = name+"@example.com", "N "+subject, name+"@example.com"
	})
}

// An address that another account presents gives it nothing until an administrator
// confirms it: an address given again inherits no approval.
func TestDeskIdentityBinding(t *testing.T) {
	e := newDeskEnv(t)
	some, buyer, root := e.person("some.one"), e.person("buyer.one"), e.deskAdmin("root")
	ticket := e.filed(some)
	decision := "/tickets/" + ticket.ID + "/approvals/" + ticket.Approvals[0].ID + "/decision"
	var me api.Me
	e.get("/api/v1/me", buyer).json(t, &me) // the first use binds

	newcomer := e.account("newcomer", "buyer.one")
	e.refused("GET", "/approvals", newcomer, "", 403, "identity-conflict")
	e.refused("GET", "/tasks", newcomer, "", 403, "identity-conflict")
	e.refused("GET", "/types", newcomer, "", 403, "identity-conflict")
	e.refused("POST", "/tickets", newcomer, screenBody(""), 403, "identity-conflict")
	e.refused("GET", "/tickets/"+ticket.ID, newcomer, "", 404, "not-found")
	e.refused("POST", decision, newcomer, `{"verdict":"approve"}`, 404, "not-found")
	var list api.Page[api.DeskTicketSummary]
	e.call("GET", "/tickets?scope=visible", newcomer, "", 200, &list)
	if list.Total != 0 {
		t.Errorf("the newcomer sees %+v", list)
	}
	me = api.Me{}
	e.get("/api/v1/me", newcomer).json(t, &me)
	if me.Desk == nil || !me.Desk.IdentityConflict || len(me.Desk.Groups) != 0 {
		t.Errorf("me: %+v", me.Desk)
	}

	// The account that held it keeps it.
	var inbox api.DeskInbox
	e.call("GET", "/approvals", buyer, "", 200, &inbox)
	if len(inbox.Items) != 1 {
		t.Fatalf("inbox: %+v", inbox)
	}

	var conflicts api.DeskIdentities
	e.call("GET", "/admin/identities", root, "", 200, &conflicts)
	if len(conflicts.Items) != 1 || conflicts.Items[0].Subject != "user:newcomer" || conflicts.Items[0].HeldBy != "user:buyer.one" {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	confirm := `{"subject":"user:newcomer","email":"Buyer.One@example.com"}`
	wantProblem(t, e.do("POST", "/api/v1/desk/admin/identities/confirm", buyer, confirm), 403, "forbidden")
	machine := e.person("machine", func(p *auth.Principal, g *api.Grant) {
		p.Email, p.Interactive, g.Principal.Interactive = "", false, false
		g.Actions = []string{api.ActionDeskUse, api.ActionDeskAdmin}
	})
	e.refused("POST", "/admin/identities/confirm", machine, confirm, 403, "human-only")
	self := e.deskAdmin("newcomer2")
	e.refused("POST", "/admin/identities/confirm", self, `{"subject":"user:newcomer2","email":"x@example.com"}`, 403, "not-eligible")
	e.refused("POST", "/admin/identities/confirm", root, `{"subject":"user:nobody","email":"buyer.one@example.com"}`, 404, "not-found")
	e.call("POST", "/admin/identities/confirm", root, confirm, 200, &conflicts)
	if len(conflicts.Items) != 1 || conflicts.Items[0].Subject != "user:buyer.one" || conflicts.Items[0].HeldBy != "user:newcomer" {
		t.Errorf("after: %+v", conflicts)
	}
	e.refused("GET", "/approvals", buyer, "", 403, "identity-conflict")
	e.decide(newcomer, ticket)

	// The audit names accounts, not addresses.
	recorded := false
	for _, a := range e.aud.Entries() {
		if a.Action == "desk.identity.confirm" {
			recorded = true
			if s := a.Target + jsonString(t, a.Details); strings.Contains(s, "@") {
				t.Errorf("audit holds an address: %s", s)
			}
		}
	}
	if !recorded {
		t.Error("no record of the confirmation")
	}
}

// A conflicted account still reads what it filed under its own subject, and does nothing
// with it; a former address stays its owner's.
func TestDeskIdentityReadsItsOwnAndKeepsFormerAddresses(t *testing.T) {
	e := newDeskEnv(t)
	some := e.person("some.one")
	ticket := e.filed(some)

	// The same account takes another address, then somebody else presents the former one.
	renamed := e.person("renamed", func(p *auth.Principal, g *api.Grant) {
		p.Subject, p.Email, g.Principal.Email = "user:some.one", "renamed@example.com", "renamed@example.com"
	})
	var mine api.DeskTicket
	e.call("GET", "/tickets/"+ticket.ID, renamed, "", 200, &mine)
	later := e.account("later", "some.one")
	e.refused("GET", "/tickets/"+ticket.ID, later, "", 404, "not-found")
	e.refused("GET", "/approvals", later, "", 403, "identity-conflict")

	// Its address is then taken from it: it reads its ticket by subject, without acting.
	if _, err := e.st.Pool.Exec(context.Background(),
		`UPDATE desk_identities SET conflict_with = 'user:other' WHERE sub = 'user:some.one'`); err != nil {
		t.Fatal(err)
	}
	mine = api.DeskTicket{}
	e.call("GET", "/tickets/"+ticket.ID, renamed, "", 200, &mine)
	if len(mine.Allowed) != 0 || !slices.Contains(mine.Blocked, api.DeskBlocked{Action: "comment", Reason: "identity-conflict"}) {
		t.Errorf("allowed %v, blocked %v", mine.Allowed, mine.Blocked)
	}
	var list api.Page[api.DeskTicketSummary]
	e.call("GET", "/tickets", renamed, "", 200, &list)
	if list.Total != 1 {
		t.Errorf("mine: %+v", list)
	}
	e.refused("POST", "/tickets/"+ticket.ID+"/cancel", renamed, "", 403, "identity-conflict")
	e.refused("POST", "/tickets/"+ticket.ID+"/comments", renamed, `{"body":"x"}`, 403, "identity-conflict")
}
