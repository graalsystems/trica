package auth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/go-jose/go-jose/v4"
)

// The token matrix of ADR 0013: which credential counts as a person at a
// keyboard. Each row changes one thing from the access token of the web UI.
func TestInteractiveTokenMatrix(t *testing.T) {
	is := newTestIssuer(t)
	rk := is.addRSA("rsa-1")
	// The web UI's client id is also an audience of the API, as with a Keycloak
	// audience mapper: its ID token passes the audience check.
	v, clk := is.verifier(func(c *OIDCConfig) {
		c.Audience = []string{"web", testAudience}
		c.InteractiveClients = []string{"web"}
	})

	person := map[string]any{
		"aud": []string{"web", "account"}, "azp": "web", "typ": "Bearer",
		"email": "Alice@Example.org", "email_verified": true, "name": "Alice Example",
		"scope": "openid email profile",
	}
	for _, tc := range []struct {
		name        string
		over        map[string]any // on top of the person's access token; nil removes
		refused     bool           // 401
		interactive bool
		email       string
	}{
		{name: "access token of the web UI", interactive: true, email: "alice@example.org"},
		{name: "ID token of the web UI", refused: true, over: map[string]any{"typ": "ID", "aud": "web"}},
		{name: "ID token marked by at_hash only", refused: true, over: map[string]any{"typ": nil, "aud": "web", "at_hash": "x"}},
		{name: "ID token marked by c_hash only", refused: true, over: map[string]any{"typ": nil, "aud": "web", "c_hash": "x"}},
		{name: "no azp, one audience that is the client", over: map[string]any{"azp": nil, "aud": "web"}, interactive: true, email: "alice@example.org"},
		{name: "no azp, several audiences", over: map[string]any{"azp": nil}, email: "alice@example.org"},
		{name: "azp that is not a string", over: map[string]any{"azp": 7, "aud": "web"}, email: "alice@example.org"},
		{name: "client credentials", over: map[string]any{"sub": "service-account-job", "azp": "job", "aud": testAudience, "email": nil, "email_verified": nil, "name": nil}},
		{name: "another client, same person", over: map[string]any{"azp": "assistant"}, email: "alice@example.org"},
		{name: "exchanged, with act", over: map[string]any{"act": map[string]any{"sub": "agent"}}, email: "alice@example.org"},
		{name: "act that is not an object", over: map[string]any{"act": "agent"}, email: "alice@example.org"},
		{name: "offline_access in scope", over: map[string]any{"scope": "openid offline_access"}, email: "alice@example.org"},
		{name: "offline_access in scp", over: map[string]any{"scp": []string{"offline_access"}}, email: "alice@example.org"},
		{name: "e-mail not verified", over: map[string]any{"email_verified": false}},
		{name: "no email_verified claim", over: map[string]any{"email_verified": nil}},
		{name: "email_verified as a string", over: map[string]any{"email_verified": "true"}},
		{name: "no e-mail", over: map[string]any{"email": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := is.claims(clk, person)
			for k, val := range tc.over {
				if val == nil {
					delete(claims, k)
				} else {
					claims[k] = val
				}
			}
			p, err := v.Verify(context.Background(), is.sign(jose.RS256, "rsa-1", rk, claims))
			if tc.refused {
				if !errors.Is(err, ErrTokenInvalid) || !IsCredentialError(err) {
					t.Fatalf("err = %v, want a refused credential (401)", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Interactive != tc.interactive || p.Email != tc.email {
				t.Errorf("interactive=%v email=%q, want %v %q", p.Interactive, p.Email, tc.interactive, tc.email)
			}
		})
	}
}

// What the principal carries from the token.
func TestOIDCPrincipalClaims(t *testing.T) {
	is := newTestIssuer(t)
	rk := is.addRSA("rsa-1")
	v, clk := is.verifier(nil)
	raw := is.sign(jose.RS256, "rsa-1", rk, is.claims(clk, map[string]any{
		"name": "Alice Example", "azp": "web", "act": map[string]any{"sub": "agent"}, "scope": "openid  email", "scp": "extra",
	}))
	p, err := v.Verify(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Alice Example" || p.ClientID != "web" || !p.Delegated || p.Actor != "agent" ||
		!slices.Equal(p.OAuthScopes, []string{"openid", "email", "extra"}) || p.Scopes != nil {
		t.Errorf("principal = %+v", p)
	}
}

// Without interactive clients nothing changes: no token is interactive, and an
// ID token is still accepted (ADR 0013).
func TestWithoutInteractiveClientsNothingChanges(t *testing.T) {
	is := newTestIssuer(t)
	rk := is.addRSA("rsa-1")
	v, clk := is.verifier(nil)
	raw := is.sign(jose.RS256, "rsa-1", rk, is.claims(clk, map[string]any{
		"typ": "ID", "azp": "web", "email": "alice@example.org", "email_verified": true,
	}))
	p, err := v.Verify(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Interactive {
		t.Error("a token is interactive without any interactive client")
	}
}

// An API token is never a person at a keyboard.
func TestAPITokenIsNotInteractive(t *testing.T) {
	ts, _ := newTokenStore(t)
	raw, _, err := ts.Create(context.Background(), &Principal{Subject: "user:alice", Kind: KindUser, Roles: []string{"admin"}},
		CreateParams{Name: "ci", Scopes: []string{ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	a := &Authenticator{Tokens: ts, Policy: ts.Policy}
	p, err := a.Authenticate(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Interactive || p.Email != "" || p.ClientID != "" {
		t.Errorf("token principal = %+v", p)
	}
}
