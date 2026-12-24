package wiring_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/store"
)

// deskToken mints a token of the desk scope in the rig's database.
func deskToken(t *testing.T, r *rig, source string) string {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, r.url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ts := &auth.TokenStore{Store: st, Policy: auth.DefaultPolicy()}
	later := time.Now().Add(time.Hour)
	secret, _, err := ts.Create(ctx, &auth.Principal{Subject: "user:owner", Kind: auth.KindUser, Roles: []string{"requester"}},
		auth.CreateParams{Name: "agent", Scopes: []string{auth.ScopeDesk}, Source: source, ExpiresAt: &later})
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

// A desk token is for /mcp/desk only: the REST API and the inventory's MCP endpoint refuse
// it (ADR 0074).
func TestDeskTokenIsRefusedOnRESTAndInventoryMCP(t *testing.T) {
	r := newRig(t, "")
	token := deskToken(t, r, "mcp:desk-clerk")
	for _, c := range [][2]string{
		{"GET", "/api/v1/me"}, {"GET", "/api/v1/objects"}, {"GET", "/api/v1/schema"}, {"POST", "/mcp"},
	} {
		if status, body := r.do(c[0], c[1], token, ""); status != http.StatusForbidden {
			t.Errorf("%s %s: %d %s", c[0], c[1], status, body)
		}
	}
}
