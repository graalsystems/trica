package transport

import (
	"context"
	"crypto/x509"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/pki"
	"github.com/graalsystems/trica/internal/transport/uplink"
)

// A client allowed to re-enrol, cut off for longer than its certificate: the
// token it enrolled with is refused and tried once, nothing it collects is
// lost, and a new token written in the same file delivers everything, without
// removing a file or restarting anything.
func TestExpiredIdentityEnrolsAgainWithANewTokenOnly(t *testing.T) {
	const ttl = time.Hour
	const source = "arista:sw-a1"
	e := newEnv(t, func(cfg *ServerConfig) { cfg.CertTTL = ttl })
	e.start()
	clk := newClock()
	cfg := e.clientCfg(source)
	cfg.Now = clk.Now
	cfg.Binding = source
	cfg.ReenrolExpired = true
	tokenFile := filepath.Join(t.TempDir(), "token")
	write := func(token string) {
		t.Helper()
		if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(cfg.EnrolToken)
	cfg.EnrolToken, cfg.EnrolTokenFile = "", tokenFile
	c := e.clientFrom(cfg)
	ctx := context.Background()
	emitAll(t, c, source+":1")
	issued := func() int {
		t.Helper()
		serials, err := e.reg.IssuedTo(ctx, source)
		if err != nil {
			t.Fatal(err)
		}
		return len(serials)
	}

	clk.Advance(2 * ttl)
	e.regTime.Advance(2 * ttl)
	// The consumed token: the server refuses it, the batches wait.
	emitAll(t, c, source+":2", source+":3", source+":4")
	if st := c.Stats(); st.Enrolments != 1 || st.Spooled != 3 {
		t.Fatalf("with a consumed token: %+v", st)
	}
	if n := issued(); n != 1 {
		t.Fatalf("a consumed token minted a certificate: %d issued", n)
	}
	if n := strings.Count(e.logs.String(), `"msg":"enrolment refused"`); n != 1 {
		t.Fatalf("the consumed token was presented %d times, want once", n)
	}

	// A token for another target: refused without being consumed.
	other, err := e.reg.NewEnrolmentToken(ctx, "arista:sw-a2", ttl)
	if err != nil {
		t.Fatal(err)
	}
	write(other)
	emitAll(t, c, source+":5")
	if st := c.Stats(); st.Enrolments != 1 || st.Spooled != 4 {
		t.Fatalf("with the token of another target: %+v", st)
	}
	var used bool
	if err := e.pool.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM enrol_tokens WHERE binding = 'arista:sw-a2'`).Scan(&used); err != nil || used {
		t.Fatalf("the other target's token was consumed: %v %v", used, err)
	}

	fresh, err := e.reg.NewEnrolmentToken(ctx, source, ttl)
	if err != nil {
		t.Fatal(err)
	}
	write(fresh)
	emitAll(t, c, source+":6")
	if st := c.Stats(); st.Enrolments != 2 || st.Spooled != 0 {
		t.Fatalf("with a new token: %+v", st)
	}
	want := []string{source + ":1", source + ":2", source + ":3", source + ":4", source + ":5", source + ":6"}
	if got := e.rec.sources(); !slices.Equal(got, want) {
		t.Fatalf("sink got %v", got)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "enrolled again with the enrolment token") || strings.Contains(logs, fresh) {
		t.Fatal("the re-enrolment must be logged, without the token")
	}
}

// A valid certificate is never replaced by the token, even a revoked one with
// a new token at hand: re-enrolment answers expiry only.
func TestRevokedIdentityDoesNotEnrolAgainByItself(t *testing.T) {
	e := newEnv(t)
	e.start()
	cfg := e.clientCfg("agent:host-01")
	cfg.ReenrolExpired = true
	c := e.clientFrom(cfg)
	ctx := context.Background()
	emitAll(t, c, "agent:host-01")
	if _, err := e.reg.RevokeBinding(ctx, "agent:host-01", "lost"); err != nil {
		t.Fatal(err)
	}
	fresh, err := e.reg.NewEnrolmentToken(ctx, "agent:host-01", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EnrolToken = fresh
	again, err := uplink.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Close)
	if code := statusOf(t, again.Emit(ctx, batch("agent:host-01"))); code != 401 {
		t.Fatalf("status %d, want 401", code)
	}
	if st := again.Stats(); st.Enrolments != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// A revocation that arrives while a certificate is being renewed revokes the
// new certificate too: it waits for the renewal, then sees it. And a renewal
// that comes after a revocation issues nothing.
func TestRenewalCannotOutrunARevocation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const binding = "agent:host-01"
	issue := func() (*x509.Certificate, error) {
		key, err := pki.GenerateKey()
		if err != nil {
			return nil, err
		}
		csrPEM, err := pki.NewCSR(key)
		if err != nil {
			return nil, err
		}
		csr, err := pki.ParseCSRPEM(csrPEM)
		if err != nil {
			return nil, err
		}
		return e.ca.IssueClient(csr, binding, time.Hour, e.regTime.Now())
	}
	first, err := e.reg.renew(ctx, binding, "none", issue)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	second, err := e.reg.renew(ctx, binding, pki.SerialString(first), func() (*x509.Certificate, error) {
		go func() {
			_, err := e.reg.RevokeBinding(ctx, binding, "lost")
			done <- err
		}()
		select {
		case err := <-done:
			done <- err // the revocation did not wait
		case <-time.After(time.Second):
		}
		return issue()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, c := range []*x509.Certificate{first, second} {
		if revoked, err := e.reg.IsRevoked(ctx, pki.SerialString(c)); err != nil || !revoked {
			t.Fatalf("certificate %s escaped the revocation: %v %v", pki.SerialString(c), revoked, err)
		}
	}
	if _, err := e.reg.renew(ctx, binding, pki.SerialString(second), issue); err == nil {
		t.Fatal("a revoked certificate was renewed")
	}
	certs, err := e.reg.Certificates(ctx)
	if err != nil || len(certs) != 2 || certs[0].RevokedAt == nil || certs[0].Reason != "lost" {
		t.Fatalf("certificates = %+v, %v", certs, err)
	}
}
