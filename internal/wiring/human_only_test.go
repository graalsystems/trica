package wiring_test

import (
	"net/http"
	"strings"
	"testing"
)

// auth.human_only_decisions reaches the API of a running server: an API token, whatever
// its scope, no longer decides.
func TestServerReservesDecisionsToPeople(t *testing.T) {
	r := newRig(t, `auth: {human_only_decisions: true, oidc: {issuer: "https://127.0.0.1:1", audience: [trica], interactive_clients: [web]}}`)
	for _, verb := range []string{"approve", "reject"} {
		code, body := r.do("POST", "/api/v1/proposals/1/"+verb, r.adminToken, "")
		if code != http.StatusForbidden || !strings.Contains(body, "urn:trica:problem:human-only") {
			t.Errorf("%s with an admin token: %d %s", verb, code, body)
		}
	}
}
