package desk_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// clerk is the source of the software agent of these tests.
const clerk = "mcp:desk-clerk"

// agent is a token of the desk scope bound to a source.
func agent(source string) *auth.Principal {
	return &auth.Principal{Subject: "token:7", Kind: auth.KindToken, Roles: []string{"requester"},
		Scopes: []string{auth.ScopeDesk}, Source: source}
}

// withAgents adds a group of agents that watches the purchases and lets agents read them
// and write notes on them.
func withAgents(mode string) [][3]string {
	return [][3]string{
		{"groups.yaml", "  office-admin:\n", "  assistants:\n    label: {en: Assistants}\n    sources: [" + clerk + "]\n  office-admin:\n"},
		{"types.yaml", "    watchers: [office-admin]\n",
			"    watchers: [office-admin, assistants]\n    agents: {mode: " + mode + "}\n"},
	}
}

func TestTokenIsAMemberThroughItsSource(t *testing.T) {
	ctx := context.Background()
	e, _ := newEngine(t, withAgents(desk.AgentsAnalysis)...)
	mine, _, err := e.File(ctx, hardware("screen"), signedIn(alice))
	if err != nil {
		t.Fatal(err)
	}
	// A type no agent works, whatever group watches it.
	other, _, err := e.File(ctx, licence("meetings-premium"), signedIn(alice))
	if err != nil {
		t.Fatal(err)
	}

	for _, ref := range []string{mine.ID, mine.Key} {
		got, err := e.Visible(ctx, ref, desk.Viewer{Principal: agent(clerk)})
		if err != nil || got.ID != mine.ID {
			t.Errorf("%s: %v %v", ref, got, err)
		}
	}
	for name, c := range map[string]struct {
		ref string
		by  *auth.Principal
	}{
		"a type without agents": {other.ID, agent(clerk)},
		"another source":        {mine.ID, agent("mcp:somebody-else")},
		"an address as source":  {mine.ID, agent(alice)},
		"not a reference":       {"1; DROP TABLE desk_tickets", agent(clerk)},
	} {
		if _, err := e.Visible(ctx, c.ref, desk.Viewer{Principal: c.by, DeskAdmin: true}); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A token of another scope is no agent, whatever source it is bound to.
	reader := agent(clerk)
	reader.Scopes = []string{auth.ScopeRead}
	if _, err := e.Visible(ctx, mine.ID, desk.Viewer{Principal: reader}); !errors.Is(err, desk.ErrHumanOnly) {
		t.Errorf("a read token: %v", err)
	}
}

// What only a person does refuses an agent, and a token exchanged for a person never
// decides, sends or cancels.
func TestMachineLimits(t *testing.T) {
	ctx := context.Background()
	e, _ := newEngine(t, withAgents(desk.AgentsAct)...)
	ticket, _, err := e.File(ctx, hardware("screen"), signedIn(alice))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := e.Store.Approvals(ctx, ticket.ID)
	if err != nil || len(lines) != 1 {
		t.Fatal(lines, err)
	}
	by := desk.Viewer{Principal: agent(clerk), DeskAdmin: true}
	gestures := map[string]func(desk.Viewer) error{
		"file": func(v desk.Viewer) error {
			_, _, err := e.File(ctx, hardware("screen"), v.Principal)
			return err
		},
		"decide": func(v desk.Viewer) error {
			_, err := e.Decide(ctx, ticket.ID, lines[0].ID, desk.Approve, "", v.Principal)
			return err
		},
		"send": func(v desk.Viewer) error {
			_, err := e.Send(ctx, ticket.ID, lines[0].ID, desk.SendRequest{}, v)
			return err
		},
		"cancel": func(v desk.Viewer) error {
			_, err := e.Cancel(ctx, ticket.ID, v)
			return err
		},
		"preview a hand-off": func(v desk.Viewer) error {
			_, err := e.PreviewHandoff(ctx, ticket.ID, lines[0].ID, v)
			return err
		},
		"give a reference": func(v desk.Viewer) error {
			_, err := e.SetReference(ctx, ticket.ID, lines[0].ID, "1", v)
			return err
		},
		"complete a task": func(v desk.Viewer) error {
			_, err := e.CompleteTask(ctx, ticket.ID, lines[0].ID, "", v)
			return err
		},
	}
	for name, do := range gestures {
		if err := do(by); !errors.Is(err, desk.ErrHumanOnly) {
			t.Errorf("an agent may %s: %v", name, err)
		}
	}
	// The requester's own exchanged token.
	exchanged := &auth.Principal{Subject: "user:" + alice, Kind: auth.KindUser, Email: alice, Delegated: true}
	for _, name := range []string{"decide", "send", "cancel"} {
		if err := gestures[name](desk.Viewer{Principal: exchanged}); !errors.Is(err, desk.ErrHumanOnly) {
			t.Errorf("an exchanged token may %s: %v", name, err)
		}
	}
}

func TestAgentDefinitions(t *testing.T) {
	bad := func(want string, edits ...[3]string) {
		t.Helper()
		b, _, err := desk.ReadPath(definitions(t, edits...))
		if err == nil {
			err = b.Validate()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %q", err, want)
		}
	}
	group := func(sources string) [3]string {
		return [3]string{"groups.yaml", "  office-admin:\n", "  assistants:\n    label: {en: Assistants}\n    sources: [" + sources + "]\n  office-admin:\n"}
	}
	agents := func(block string) [3]string {
		return [3]string{"types.yaml", "    watchers: [office-admin]\n", "    watchers: [office-admin]\n    agents: " + block + "\n"}
	}
	bad("is not a source", group("clerk"))
	bad("is not a source", group(`"user:someone"`))
	bad("listed twice", group(clerk+", "+clerk))
	bad("agents needs a mode", agents("{}"))
	bad("go with mode act", agents("{mode: analysis, may_resolve: true}"))
	bad("unknown group", agents("{mode: act, groups: [nobody]}"))
	// A machine approves nothing, not even as a fallback.
	bad("machine sources", group(clerk), [3]string{"types.yaml", "fallback: [purchasing, direction]", "fallback: [assistants, direction]"})
}
