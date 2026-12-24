package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect/arista"
	"github.com/graalsystems/trica/internal/pki"
	"github.com/graalsystems/trica/internal/transport"
	"github.com/graalsystems/trica/internal/transport/uplink"
	"github.com/graalsystems/trica/pkg/sdk"
)

// "enrol list" shows what was issued and "enrol revoke" makes the server
// refuse it, by identity or by serial.
func TestEnrolListAndRevokeCertificates(t *testing.T) {
	e := newAdminEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, delivered := e.transport(ctx)

	enrolled := map[string]*uplink.Client{}
	send := func(source string) error {
		b := sdk.NewBatch(source, sdk.ScopePartial)
		b.Object("h", "device").Identify("name", source)
		return enrolled[source].Emit(ctx, b)
	}
	serials := map[string]string{}
	for _, src := range []string{"arista:sw-a1", "arista:sw-a2"} {
		out, errOut, err := e.run("enrol", "create", "--binding", src)
		if err != nil {
			t.Fatalf("%v\n%s", err, errOut)
		}
		enrolled[src] = e.client(addr, t.TempDir(), strings.TrimSpace(out), "")
		if err := send(src); err != nil {
			t.Fatal(err)
		}
		serials[src] = pki.SerialString(enrolled[src].Certificate())
	}
	list := func(args ...string) string {
		t.Helper()
		out, errOut, err := e.run(append([]string{"enrol", "list"}, args...)...)
		if err != nil {
			t.Fatalf("enrol list: %v\n%s", err, errOut)
		}
		return out
	}
	row := func(out, serial string) []string {
		t.Helper()
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[1] == serial {
				return f
			}
		}
		t.Fatalf("serial %s not listed:\n%s", serial, out)
		return nil
	}
	all := list()
	for src, serial := range serials {
		f := row(all, serial)
		want := enrolled[src].Certificate().NotAfter.UTC().Format(time.RFC3339)
		if f[0] != src || f[3] != want || f[4] != "-" {
			t.Fatalf("row of %s: %q", src, f)
		}
	}
	if out := list("--binding", "arista:sw-a2"); strings.Contains(out, "arista:sw-a1") || !strings.Contains(out, serials["arista:sw-a2"]) {
		t.Fatalf("--binding:\n%s", out)
	}

	refused := func(source string) {
		t.Helper()
		var se *uplink.StatusError
		if err := send(source); !errors.As(err, &se) || se.Code != http.StatusUnauthorized {
			t.Fatalf("%s after revocation: %v, want a 401", source, err)
		}
	}
	_, errOut, err := e.run("enrol", "revoke", "--binding", "arista:sw-a1", "--reason", "decommissioned")
	if err != nil || !strings.Contains(errOut, "1 certificate(s)") {
		t.Fatalf("revoke by identity: %v\n%s", err, errOut)
	}
	refused("arista:sw-a1")
	if f := row(list(), serials["arista:sw-a1"]); f[4] == "-" || f[5] != "decommissioned" {
		t.Fatalf("revoked row: %q", f)
	}
	if err := send("arista:sw-a2"); err != nil {
		t.Fatalf("the other target must keep working: %v", err)
	}

	// A second certificate of sw-a2 (as a renewal leaves): revoking one serial
	// says that another is still valid.
	_, errOut, err = e.run("enrol", "create", "--binding", "arista:sw-a2")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	out, _, err := e.run("enrol", "create", "--binding", "arista:sw-a2")
	if err != nil {
		t.Fatal(err)
	}
	first := enrolled["arista:sw-a2"]
	enrolled["arista:sw-a2"] = e.client(addr, t.TempDir(), strings.TrimSpace(out), "")
	if err := send("arista:sw-a2"); err != nil {
		t.Fatal(err)
	}
	_, errOut, err = e.run("enrol", "revoke", "--serial", strings.ToUpper(serials["arista:sw-a2"]))
	if err != nil || !strings.Contains(errOut, "1 other certificate(s)") {
		t.Fatalf("revoke by serial: %v\n%s", err, errOut)
	}
	if err := send("arista:sw-a2"); err != nil {
		t.Fatalf("only that certificate is revoked: %v", err)
	}
	enrolled["arista:sw-a2"] = first
	refused("arista:sw-a2")
	before := len(delivered())
	refused("arista:sw-a2")
	if len(delivered()) != before {
		t.Fatal("a revoked certificate delivered a batch")
	}

	for name, args := range map[string][]string{
		"nothing named":           {"enrol", "revoke"},
		"two selectors":           {"enrol", "revoke", "--binding", "arista:sw-a1", "--serial", "ab"},
		"reason for a token":      {"enrol", "revoke", "--id", "0123456789abcdef", "--reason", "x"},
		"invalid binding":         {"enrol", "revoke", "--binding", "arista"},
		"nothing left to revoke":  {"enrol", "revoke", "--binding", "arista:sw-a1"},
		"unknown identity":        {"enrol", "revoke", "--binding", "arista:sw-zz"},
		"unknown serial":          {"enrol", "revoke", "--serial", "deadbeef"},
		"serial already revoked":  {"enrol", "revoke", "--serial", serials["arista:sw-a1"]},
		"list of an invalid name": {"enrol", "list", "--binding", "arista"},
	} {
		if _, _, err := e.run(args...); err == nil {
			t.Errorf("%s: %v accepted", name, args)
		}
	}
}

// expiredIdentity writes, in dir, an identity of source signed by the server's
// CA whose validity ended an hour ago.
func expiredIdentity(t *testing.T, caDir, dir, source string) {
	t.Helper()
	ca, err := pki.LoadOrCreateCA(caDir, "trica transport CA", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := pki.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	csrPEM, err := pki.NewCSR(key)
	if err != nil {
		t.Fatal(err)
	}
	var csr *x509.CertificateRequest
	if csr, err = pki.ParseCSRPEM(csrPEM); err != nil {
		t.Fatal(err)
	}
	cert, err := ca.IssueClient(csr, source, time.Hour, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := pki.MarshalKeyPEM(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTemp(t, dir, uplink.IdentityFile, string(keyPEM)+string(pki.CertPEM(cert)))
}

// remoteSetup is a running server and a collector configuration with one
// Arista target whose token file the test rewrites.
func remoteSetup(t *testing.T) (reg *transport.Registry, cfg, tokenFile, state, caFile string, last func() (health, bool)) {
	t.Helper()
	addr, caFile, pool := transportServer(t)
	f := arista.NewFakeArista(arista.EOS414)
	t.Cleanup(f.Close)
	dir := t.TempDir()
	pw := writeTemp(t, dir, "pw", arista.FakePassword)
	targets := writeTemp(t, dir, "targets.yaml", fmt.Sprintf(
		"targets:\n  - {kind: arista, name: sw-a1, address: %s, username: %s, password: \"file:%s\", interval: 200ms, timeout: 10s}\n",
		f.URL(), arista.FakeUsername, pw))
	tokenFile = filepath.Join(dir, "token")
	state = filepath.Join(dir, "state")
	cfg = writeTemp(t, dir, "collector.yaml", fmt.Sprintf(
		"server_url: https://%s\nserver_name: localhost\nca_file: %s\nstate_dir: %s\ntargets_file: %s\nflush_interval: 100ms\nenrol_token_files:\n  \"arista:sw-a1\": %s\n",
		addr, caFile, state, targets, tokenFile))
	return transport.NewRegistry(pool), cfg, tokenFile, state, caFile,
		func() (h health, ok bool) { return sourceHealth(t, pool, "arista:sw-a1") }
}

// A collector that finds its certificate expired and a new token mounted
// enrols again and delivers, with nothing to remove by hand.
func TestRemoteCollectorEnrolsAgainAfterExpiry(t *testing.T) {
	reg, cfg, tokenFile, state, caFile, health := remoteSetup(t)
	expiredIdentity(t, filepath.Dir(caFile), filepath.Join(state, "arista_sw-a1"), "arista:sw-a1")
	token, err := reg.NewEnrolmentToken(context.Background(), "arista:sw-a1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	startCollector(t, cfg)
	waitUntil(t, "a batch after the re-enrolment", func() bool { h, ok := health(); return ok && h.ok })
}

// A collector given the token of another target does not consume it.
func TestRemoteCollectorRefusesTheTokenOfAnotherTarget(t *testing.T) {
	reg, cfg, tokenFile, state, _, health := remoteSetup(t)
	ctx := context.Background()
	other, err := reg.NewEnrolmentToken(ctx, "arista:sw-a2", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenFile, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := startCollector(t, cfg)
	time.Sleep(2 * time.Second)
	stop()
	if _, ok := health(); ok {
		t.Fatal("a batch got through")
	}
	if _, err := os.Stat(filepath.Join(state, "arista_sw-a1", uplink.IdentityFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the collector took an identity from another target's token: %v", err)
	}
	if found, err := reg.RevokeEnrolmentToken(ctx, transport.TokenID(other)); err != nil || !found {
		t.Fatalf("the other target's token was consumed: %v %v", found, err)
	}
}

// Revoke, mint a token, reset-identity, restart: the collector is back.
func TestRemoteCollectorResetIdentity(t *testing.T) {
	reg, cfg, tokenFile, state, _, health := remoteSetup(t)
	ctx := context.Background()
	mint := func() {
		t.Helper()
		token, err := reg.NewEnrolmentToken(ctx, "arista:sw-a1", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reset := func(args ...string) (string, error) {
		var out syncBuffer
		err := run(ctx, append([]string{"collector", "reset-identity", "--config", cfg}, args...), nil, &out, &out, os.Getenv)
		return out.String(), err
	}
	identity := filepath.Join(state, "arista_sw-a1", uplink.IdentityFile)

	if _, err := reset("--target", "arista:sw-a1"); err == nil {
		t.Fatal("reset without a token file accepted")
	}
	mint()
	if _, err := reset("--target", "arista:sw-a1"); err == nil {
		t.Fatal("reset without an identity accepted")
	}
	stop := startCollector(t, cfg)
	waitUntil(t, "the first batch", func() bool { h, ok := health(); return ok && h.ok })
	stop()
	spooled := writeTemp(t, filepath.Join(state, "arista_sw-a1", "spool"), "keep-me", "x")
	if _, err := reg.RevokeBinding(ctx, "arista:sw-a1", "test"); err != nil {
		t.Fatal(err)
	}
	// Without a new token the identity stays: the collector could not come back.
	for _, content := range []string{"", "\n"} {
		if err := os.Remove(tokenFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if content != "" {
			writeTemp(t, filepath.Dir(tokenFile), filepath.Base(tokenFile), content)
		}
		if _, err := reset("--target", "arista:sw-a1"); err == nil {
			t.Fatalf("reset with token file %q accepted", content)
		}
		if _, err := os.Stat(identity); err != nil {
			t.Fatalf("a refused reset removed the identity: %v", err)
		}
	}
	mint()
	for name, args := range map[string][]string{
		"no target":      nil,
		"invalid target": {"--target", "arista"},
		"unknown target": {"--target", "arista:sw-zz"},
		"extra argument": {"--target", "arista:sw-a1", "extra"},
	} {
		if _, err := reset(args...); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(identity); err != nil {
		t.Fatalf("a refused reset removed the identity: %v", err)
	}
	if out, err := reset("--target", "arista:sw-a1"); err != nil || !strings.Contains(out, "restart the collector") {
		t.Fatalf("reset: %v\n%s", err, out)
	}
	if _, err := os.Stat(identity); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("identity still there: %v", err)
	}
	if _, err := os.Stat(spooled); err != nil {
		t.Fatalf("the spool was touched: %v", err)
	}
	before, _ := health()
	stop = startCollector(t, cfg)
	defer stop()
	waitUntil(t, "a batch under the new identity", func() bool { h, _ := health(); return h.ok && h.attempt.After(before.attempt) })
}

func TestCollectorRefusesAMistypedSubcommand(t *testing.T) {
	var out syncBuffer
	err := run(context.Background(), []string{"collector", "reset-identiy"}, nil, &out, &out, os.Getenv)
	if err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("err = %v", err)
	}
}
