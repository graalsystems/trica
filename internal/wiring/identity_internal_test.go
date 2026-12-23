package wiring

import (
	"slices"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/server"
)

// What the verifier learnt about a person reaches the API, and the configured
// interactive clients reach the verifier.
func TestIdentityReachesTheAPI(t *testing.T) {
	cfg := oidcConfig(&server.OIDCConfig{InteractiveClients: []string{"web"}}, auth.DefaultPolicy())
	if !slices.Equal(cfg.InteractiveClients, []string{"web"}) {
		t.Errorf("interactive clients given to the verifier: %v", cfg.InteractiveClients)
	}
	p, err := toAPI(&auth.Principal{Subject: "user:abc", Kind: auth.KindUser, Email: "alice@example.org", Name: "Alice", Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Subject != "abc" || p.Email != "alice@example.org" || p.Name != "Alice" || !p.Interactive {
		t.Errorf("api principal = %+v", p)
	}
}
