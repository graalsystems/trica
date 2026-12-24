package auth

import (
	"context"
	"errors"
	"testing"
)

// A token of an MCP audience is a credential only where the context says it is an MCP
// endpoint, and is never a person at a keyboard (ADR 0083).
func TestMCPAudience(t *testing.T) {
	is := newTestIssuer(t)
	rk := is.addRSA("rsa-1")
	v, clk := is.verifier(func(c *OIDCConfig) {
		c.Audience = []string{testAudience}
		c.MCPAudience = []string{"trica-mcp"}
		c.InteractiveClients = []string{"web"}
	})
	token := func(aud ...string) string {
		return is.sign("RS256", "rsa-1", rk, is.claims(clk, map[string]any{
			"aud": aud, "azp": "web", "email": "alice@example.org", "email_verified": true,
		}))
	}
	mcp := AllowMCPAudience(context.Background())

	p, err := v.Verify(mcp, token("trica-mcp"))
	if err != nil || p.Interactive || p.Email != "alice@example.org" {
		t.Fatalf("on an MCP endpoint: %+v, %v", p, err)
	}
	if _, err := v.Verify(context.Background(), token("trica-mcp")); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("elsewhere: %v", err)
	}
	// A token of the API's own audience is what it was, wherever it is presented.
	for _, ctx := range []context.Context{context.Background(), mcp} {
		if p, err = v.Verify(ctx, token(testAudience, "trica-mcp")); err != nil || !p.Interactive {
			t.Errorf("both audiences: %+v, %v", p, err)
		}
	}
	if _, err := v.Verify(mcp, token("somebody-else")); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("another audience: %v", err)
	}
}
