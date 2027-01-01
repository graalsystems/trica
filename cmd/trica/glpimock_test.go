package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/desk/provider/glpi"
)

func TestGLPIMockUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"other"}, {"serve", "extra"}, {"cert", "--nope"}} {
		var out, errb bytes.Buffer
		if err := runGLPIMock(context.Background(), args, &out, &errb); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
	var errb bytes.Buffer
	if err := run(context.Background(), []string{"glpi-mock"}, nil, &bytes.Buffer{}, &errb, func(string) string { return "" }); err == nil || !strings.Contains(errb.String(), "glpi-mock serve") {
		t.Fatalf("dispatch: %v %q", err, errb.String())
	}
	for name, args := range map[string][]string{
		"missing seed file":  {"cert", "--tls-seed", "file:/nonexistent/seed"},
		"empty token":        {"serve", "--app-token", "env:TRICA_TEST_UNSET_TOKEN"},
		"bad reference":      {"serve", "--admin-token", "plain"},
		"address in use":     {"serve", "--addr", "256.0.0.1:1"},
		"bad user token ref": {"serve", "--user-token", "file:/nonexistent/token"},
	} {
		if err := runGLPIMock(context.Background(), args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestGLPIMockCertIsStable(t *testing.T) {
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed")
	if err := os.WriteFile(seed, []byte("a seed of our own\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cert := func(args ...string) string {
		var out bytes.Buffer
		if err := runGLPIMock(context.Background(), append([]string{"cert"}, args...), &out, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	a := cert("--tls-seed", "file:"+seed, "--tls-name", "mock.example.test")
	if !strings.HasPrefix(a, "-----BEGIN CERTIFICATE-----") || a != cert("--tls-seed", "file:"+seed, "--tls-name", "mock.example.test") {
		t.Fatal("the same seed and names must print the same certificate")
	}
	if a == cert("--tls-name", "mock.example.test") || a == cert("--tls-seed", "file:"+seed, "--tls-name", "other.example.test") {
		t.Fatal("another seed or other names must print another certificate")
	}
	if _, _, err := glpi.MockCertificate("", []string{"x"}); err == nil {
		t.Fatal("empty seed accepted")
	}
	if _, _, err := glpi.MockCertificate("s", nil); err == nil {
		t.Fatal("no name accepted")
	}
}

// TestGLPIMockServesTheClient starts `trica glpi-mock serve` and drives it
// with the real client, which trusts only the certificate `cert` printed.
func TestGLPIMockServesTheClient(t *testing.T) {
	dir := t.TempDir()
	write := func(name, v string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return "file:" + p
	}
	seed, app, user, admin := write("seed", "seed"), write("app", "app-secret"), write("user", "user-secret"), write("admin", "admin-secret")

	var pemOut bytes.Buffer
	if err := runGLPIMock(context.Background(), []string{"cert", "--tls-seed", seed, "--tls-name", "127.0.0.1"}, &pemOut, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	var logs bytes.Buffer
	go func() {
		served <- runGLPIMock(ctx, []string{"serve", "--addr", addr, "--tls-seed", seed, "--tls-name", "127.0.0.1",
			"--app-token", app, "--user-token", user, "--admin-token", admin}, &bytes.Buffer{}, &logs)
	}()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pemOut.Bytes()) {
		t.Fatal("no certificate printed")
	}
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	base := "https://" + addr
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := hc.Get(base + "/healthz")
		if err == nil {
			res.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the mock never answered: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	c, err := glpi.New(glpi.Config{BaseURL: base + "/apirest.php", AppToken: collect.Secret(app), UserToken: collect.Secret(user), HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	created, err := c.CreateTicket(context.Background(), glpi.NewTicket{Reference: "REQ-000001", Title: "A laptop", Body: "For a new joiner"})
	if err != nil {
		t.Fatal(err)
	}
	if id, found, err := c.FindByReference(context.Background(), "REQ-000001"); err != nil || !found || id != created.ID {
		t.Fatalf("find: %d %v %v", id, found, err)
	}

	// A person of the provider solves it on the admin plane; the client reads it back.
	req, _ := http.NewRequest(http.MethodPost, base+"/__admin/tickets/1/status", strings.NewReader(`{"status": 5}`))
	req.Header.Set("X-Mock-Admin-Token", "admin-secret")
	res, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("admin: %d", res.StatusCode)
	}
	got, err := c.GetTicket(context.Background(), created.ID)
	if err != nil || got.State != glpi.StateSolved {
		t.Fatalf("state: %+v %v", got, err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Another certificate is refused: the client does not talk to just anyone.
	other, _, _ := glpi.MockCertificate("another seed", []string{"127.0.0.1"})
	otherRoots := x509.NewCertPool()
	otherRoots.AddCert(other.Leaf)
	strict := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: otherRoots, MinVersion: tls.VersionTLS12}}}
	if _, err := strict.Get(base + "/healthz"); err == nil {
		t.Fatal("a client trusting another certificate got through")
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	var line map[string]any
	if err := json.Unmarshal(bytes.SplitN(logs.Bytes(), []byte("\n"), 2)[0], &line); err != nil || line["admin_plane"] != true {
		t.Fatalf("log %q: %v", logs.String(), err)
	}
	for _, secret := range []string{"app-secret", "user-secret", "admin-secret", "seed\n"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("a secret reached the log: %q", secret)
		}
	}
}
