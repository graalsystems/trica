package wiring_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
	"github.com/graalsystems/trica/internal/wiring"
)

// A real server in the portal role (ADR 0080): it waits for somebody else to migrate, its
// http.addr has the probes and the metrics only, the portal serves a signed-in person, and
// neither the sweeper nor the transport runs.
func TestPortalRoleServer(t *testing.T) {
	if os.Getenv(server.EnvDatabaseURL) != "" {
		t.Skip(server.EnvDatabaseURL + " is set; it would override the test database")
	}
	issuer, person := portalIssuer(t)
	url := testdb.NewURL(t)
	cfg, err := server.LoadConfig(writeFile(t, "c.yaml", fmt.Sprintf(`
role: portal
database: {url_file: %s}
http: {addr: "127.0.0.1:0", portal_addr: "127.0.0.1:0"}
sweep_interval: 10ms
auth:
  oidc: {issuer: %q, audience: [trica], interactive_clients: [trica-web]}
`, writeFile(t, "url", url), issuer.URL)))
	if err != nil {
		t.Fatal(err)
	}
	w := wiring.New(cfg, "test")
	w.SetOIDCClient(issuer.Client())
	srv := server.New(cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)), "test", w.Components()...)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("server: %v", err)
		}
	})
	deadline := time.Now().Add(patience)
	for srv.Addr() == "" || w.PortalAddr() == "" {
		if time.Now().After(deadline) {
			t.Fatal("the server never listened")
		}
		time.Sleep(10 * time.Millisecond)
	}

	get := func(base, path, token string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}

	if code, body := get(srv.Addr(), "/readyz", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("readyz on a database nobody migrated: %d %s", code, body)
	}
	st, err := store.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	// One migration behind is not ready either.
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.MigrateDownOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code, body := get(srv.Addr(), "/readyz", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("readyz one migration behind: %d %s", code, body)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code, body := get(srv.Addr(), "/readyz", ""); code != http.StatusOK {
		t.Fatalf("readyz after the migrations: %d %s", code, body)
	}

	if code, body := get(w.PortalAddr(), "/api/v1/me", person); code != http.StatusOK {
		t.Fatalf("a person on the portal: %d %s", code, body)
	}
	for _, p := range []string{"/", "/api/v1/me", "/api/v1/objects", "/mcp", "/portal"} {
		if code, body := get(srv.Addr(), p, person); code != http.StatusNotFound {
			t.Errorf("GET %s on http.addr: %d %s, want 404", p, code, body)
		}
	}
	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		if code, body := get(w.PortalAddr(), p, ""); code != http.StatusNotFound {
			t.Errorf("GET %s on the portal: %d %s, want 404", p, code, body)
		}
	}
	if a := w.TransportAddr(); a != "" {
		t.Errorf("the transport listens on %s", a)
	}
	// Twenty sweep intervals later, no sweep has run.
	time.Sleep(200 * time.Millisecond)
	code, metrics := get(srv.Addr(), "/metrics", "")
	if code != http.StatusOK || !strings.Contains(metrics, "\ntrica_absence_sweeps_total 0\n") {
		t.Errorf("sweeps in the portal role: %d", code)
	}
	for _, absent := range []string{"trica_audit_head_id", "trica_deduce"} {
		if strings.Contains(metrics, absent) {
			t.Errorf("metric %s: a background worker of the full role runs", absent)
		}
	}
}
