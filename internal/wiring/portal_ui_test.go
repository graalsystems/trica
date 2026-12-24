package wiring_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The page served by the portal listener is told there is no console behind it; the one
// served by the main listener is not.
func TestPortalPageIsToldItHasNoConsole(t *testing.T) {
	issuer, _ := portalIssuer(t)
	r := newRig(t, `
http: {addr: "127.0.0.1:0", portal_addr: "127.0.0.1:0"}
auth:
  oidc:
    issuer: "`+issuer.URL+`"
    audience: [trica]
`, func(r *rig) { r.oidcClient = issuer.Client() })
	config := func(base string) string {
		t.Helper()
		res, err := http.Get(base + "/ui-config.json") //nolint:noctx // a test against a local listener
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := config("http://" + r.portalAddr()); !strings.Contains(got, `"portal_only":true`) {
		t.Errorf("portal listener: %s", got)
	}
	if got := config(r.base); strings.Contains(got, "desk") {
		t.Errorf("main listener without a desk block: %s", got)
	}
}
