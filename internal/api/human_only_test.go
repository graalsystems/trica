package api_test

import (
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// With HumanOnlyDecisions, only a person at a keyboard decides a proposal: neither an API
// token nor a non-interactive identity does, whatever rights they hold.
func TestHumanOnlyDecisions(t *testing.T) {
	grant := func(subject string, kind api.PrincipalKind, interactive bool, actions ...string) api.Grant {
		return api.Grant{Principal: api.Principal{Subject: subject, Kind: kind, Interactive: interactive}, Actions: actions}
	}
	read, approve := api.ActionRead, api.ActionApprove
	run := func(t *testing.T, on bool) {
		e := newEnv(t, reconcile.Policy{Propose: []string{"mcp:*"}}, func(c *api.Config) { c.HumanOnlyDecisions = on })
		e.auth.Tokens["t-person"] = grant("alice", api.KindUser, true, read, approve)
		e.auth.Tokens["t-program"] = grant("batch-job", api.KindUser, false, read, approve)
		e.auth.Tokens["t-token"] = grant("7", api.KindToken, false, read, approve)
		propose := func(name string) string {
			b := userBatch("", func(b *sdk.Batch) {
				b.Object("n", "device").Identify("name", name).Set("role", "server")
			})
			r := e.do("POST", "/api/v1/batches", tokMCP, batchJSON(t, b))
			wantStatus(t, r, 202)
			return itoa(int64(r.obj(t)["result"].(map[string]any)["proposal_id"].(float64)))
		}
		approved, rejected := propose("srv-02"), propose("srv-03")
		if on {
			for _, tok := range []string{"t-program", "t-token"} {
				wantProblem(t, e.do("POST", "/api/v1/proposals/"+approved+"/approve", tok, nil), 403, "human-only")
				wantProblem(t, e.do("POST", "/api/v1/proposals/"+rejected+"/reject", tok, nil), 403, "human-only")
			}
			// The right to approve is checked first, and a person keeps deciding.
			wantProblem(t, e.do("POST", "/api/v1/proposals/"+approved+"/approve", tokReader, nil), 403, "forbidden")
			wantStatus(t, e.do("POST", "/api/v1/proposals/"+approved+"/approve", "t-person", nil), 200)
			wantStatus(t, e.do("POST", "/api/v1/proposals/"+rejected+"/reject", "t-person", nil), 200)
			denied := 0
			for _, a := range e.aud.Entries() {
				if a.Actor == "batch-job" && a.Outcome == api.OutcomeDenied {
					denied++
				}
			}
			if denied != 2 {
				t.Errorf("%d refused decisions of batch-job audited, want 2", denied)
			}
			return
		}
		// Off (the default), the action alone decides.
		wantStatus(t, e.do("POST", "/api/v1/proposals/"+approved+"/approve", "t-token", nil), 200)
		wantStatus(t, e.do("POST", "/api/v1/proposals/"+rejected+"/reject", "t-program", nil), 200)
	}
	t.Run("off", func(t *testing.T) { run(t, false) })
	t.Run("on", func(t *testing.T) { run(t, true) })
}
