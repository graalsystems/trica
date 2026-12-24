package wiring_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/graalsystems/trica/internal/auth"
)

// portalIssuer is an OIDC provider over TLS with one key, and a token it signed for a person.
func portalIssuer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv, sign := oidcIssuer(t)
	return srv, sign(map[string]any{"sub": "person", "azp": "trica-web"})
}

// oidcIssuer is an OIDC provider over TLS with one key, and the function that signs a
// token of it: claims beside the issuer, the audience "trica" and the validity.
func oidcIssuer(t *testing.T) (*httptest.Server, func(claims map[string]any) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Use: "sig", Algorithm: "RS256"}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": srv.URL, "jwks_uri": srv.URL + "/jwks"})
	}))
	t.Cleanup(srv.Close)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	return srv, func(claims map[string]any) string {
		t.Helper()
		now := time.Now()
		all := map[string]any{"iss": srv.URL, "aud": "trica", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
		maps.Copy(all, claims)
		raw, err := jwt.Signed(signer).Claims(all).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
}

// portalAddr waits for the portal to listen: it is a background component.
func (r *rig) portalAddr() string {
	r.t.Helper()
	deadline := time.Now().Add(patience)
	for {
		if a := r.w.PortalAddr(); a != "" {
			return a
		}
		if time.Now().After(deadline) {
			r.t.Fatal("the portal never listened")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A real server with http.portal_addr: the second listener knows a person signed in through
// OIDC, refuses every API token, and has nothing but the declared paths.
func TestPortalListener(t *testing.T) {
	issuer, person := portalIssuer(t)
	r := newRig(t, `
http: {addr: "127.0.0.1:0", portal_addr: "127.0.0.1:0"}
auth:
  oidc:
    issuer: "`+issuer.URL+`"
    audience: [trica]
    interactive_clients: [trica-web]
`, func(r *rig) { r.oidcClient = issuer.Client() })
	portal := "http://" + r.portalAddr()

	on := func(base, method, path, token string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		// No redirect is followed: a 301 is not a 404.
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}

	if code, body := on(portal, "GET", "/api/v1/me", person); code != http.StatusOK || !strings.Contains(body, `"subject":"person"`) {
		t.Fatalf("a person on the portal: %d %s", code, body)
	}
	for name, token := range map[string]string{"an administrator's API token": r.adminToken, "a read token": r.readToken, "no credential": "", "a forged token": auth.TokenPrefix + "1_forged"} {
		if code, body := on(portal, "GET", "/api/v1/me", token); code != http.StatusUnauthorized {
			t.Errorf("%s on the portal: %d %s, want 401", name, code, body)
		}
	}
	// A desk route is there, and takes no API token either.
	if code, body := on(portal, "GET", "/api/v1/desk/tickets", r.adminToken); code != http.StatusUnauthorized {
		t.Errorf("an API token on a desk route of the portal: %d %s, want 401", code, body)
	}
	// The main listener is unchanged.
	if code, body := on(r.base, "GET", "/api/v1/me", r.adminToken); code != http.StatusOK {
		t.Fatalf("an API token on the main listener: %d %s", code, body)
	}

	for _, p := range []string{"/", "/portal", "/portal/tickets", "/oidc/callback", "/ui-config.json"} {
		if code, body := on(portal, "GET", p, ""); code != http.StatusOK {
			t.Errorf("GET %s: %d %s", p, code, body)
		}
	}
	for _, p := range []string{
		"/healthz", "/readyz", "/metrics", "/mcp", "/mcp/", "/api/v1/objects", "/api/v1/healthz", "/api/v1/openapi.json",
		"/api/v1/desk/admin/blocked", "/api/v1/desk/nothing", "/objects", "/assets/..%2f..%2fmetrics", "//metrics", "/portal/../metrics",
	} {
		for _, m := range []string{"GET", "POST"} {
			if code, body := on(portal, m, p, r.adminToken); code != http.StatusNotFound {
				t.Errorf("%s %s: %d %s, want 404", m, p, code, body)
			}
		}
	}
	if code, _ := on(portal, "DELETE", "/api/v1/me", person); code != http.StatusNotFound {
		t.Errorf("DELETE /api/v1/me: %d, want 404", code)
	}

	// "OPTIONS *" is answered by net/http itself unless told otherwise.
	conn, err := net.Dial("tcp", r.portalAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "OPTIONS * HTTP/1.1\r\nHost: portal.example.com\r\nConnection: close\r\n\r\n")
	raw, err := io.ReadAll(conn)
	if err != nil || !strings.HasPrefix(string(raw), "HTTP/1.1 404") {
		t.Errorf("OPTIONS *: %v %q", err, raw)
	}
}
