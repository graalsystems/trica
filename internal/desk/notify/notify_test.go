package notify

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/collect"
)

func TestEveryMailIsWrittenInEveryLanguage(t *testing.T) {
	names := []string{ApprovalRequested, ApprovalReminder, ApprovalBlocked, TaskOpen, TaskReminder, TicketResolved,
		TicketRejected, DefinitionsActivated,
		WebhookRefused}
	data := Data{Key: "REQ-000001", Link: "https://desk.example.com/portal/tickets/REQ-000001", Revision: 2,
		Groups: []string{"purchasing", "direction"}}
	types := map[string]string{"en": "Hardware", "fr": "Matériel"}
	for _, name := range names {
		for _, l := range Languages() {
			subject, body, err := Compose([]string{l}, name, data, types)
			if err != nil || subject == "" || !strings.Contains(body, data.Link) {
				t.Errorf("%s %s: %q %q %v", name, l, subject, body, err)
			}
		}
	}
	subject, body, err := Compose([]string{"fr", "en"}, ApprovalRequested, data, types)
	if err != nil || !strings.Contains(subject, "approbation") || !strings.Contains(body, "Matériel") ||
		!strings.Contains(body, "Hardware") {
		t.Error(subject, body, err)
	}
	if _, _, err := Compose([]string{"xx"}, TaskOpen, data, types); err == nil {
		t.Error("an unknown language")
	}
	if Label(map[string]string{"en": "a"}, "fr") != "a" {
		t.Error("no fallback to English")
	}
}

// certificate is a self-signed one for 127.0.0.1, with the file that trusts it.
func certificate(t *testing.T) (*tls.Config, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, ca
}

func fake(t *testing.T, conf *tls.Config) *FakeSMTP {
	t.Helper()
	f, err := NewFakeSMTP(conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func send(t *testing.T, c SMTP, to string) error {
	t.Helper()
	s, err := NewSMTP(c)
	if err != nil {
		t.Fatal(err)
	}
	return s.Send(context.Background(), Message{ID: "7", To: to, Subject: "Résolu", Body: "one\n.dot\nété\n"})
}

func TestSMTPOverStartTLSWithAPassword(t *testing.T) {
	conf, ca := certificate(t)
	f := fake(t, conf)
	password := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(password, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := SMTP{Host: "127.0.0.1", Port: f.Port(), CAFile: ca, From: "Desk <desk@example.com>", Username: "mailer",
		Password: collect.Secret("file:" + password)}
	if err := send(t, c, "some.one@example.com"); err != nil {
		t.Fatal(err)
	}
	got := f.Received()
	if len(got) != 1 || !got[0].Secure || got[0].From != "desk@example.com" || got[0].To != "some.one@example.com" ||
		got[0].Subject != "Résolu" || got[0].Body != "one\n.dot\nété\n" {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(got[0].Raw, "Message-ID: <desk.7@example.com>") || len(f.Auths()) != 1 {
		t.Error(got[0].Raw, f.Auths())
	}
	// A certificate nobody trusts gets nothing.
	c.CAFile = ""
	var failure *SendError
	if err := send(t, c, "some.one@example.com"); !errors.As(err, &failure) || failure.Step != "starttls" {
		t.Error(err)
	}
	c.CAFile, c.Password = ca, "file:/nonexistent"
	if err := send(t, c, "some.one@example.com"); !errors.As(err, &failure) || failure.Step != "password" {
		t.Error(err)
	}
}

func TestSMTPFailuresQuoteNothing(t *testing.T) {
	f := fake(t, nil)
	c := SMTP{Host: "127.0.0.1", Port: f.Port(), From: "desk@example.com"}
	var failure *SendError
	// STARTTLS is required by default: a server without it gets nothing.
	if err := send(t, c, "some.one@example.com"); !errors.As(err, &failure) || failure.Step != "starttls" {
		t.Fatal(err)
	}
	c.TLS = TLSNone
	f.Refuse(550)
	err := send(t, c, "some.one@example.com")
	if !errors.As(err, &failure) || failure.Code != 550 || strings.Contains(err.Error(), "some.one") {
		t.Fatal(err)
	}
	if err := send(t, c, "not an address"); !errors.As(err, &failure) {
		t.Error(err)
	}
	c.TLS = TLSImplicit
	if err := send(t, c, "some.one@example.com"); err == nil {
		t.Error("implicit TLS to a plain server")
	}
	c.Port = 1
	if err := send(t, c, "some.one@example.com"); !errors.As(err, &failure) || failure.Step != "connect" {
		t.Error(err)
	}
	if len(f.Received()) != 0 {
		t.Error(f.Received())
	}
}

func TestSenderSettings(t *testing.T) {
	for name, c := range map[string]SMTP{
		"bad from": {Host: "h", From: "nobody"},
		"no ca":    {Host: "h", From: "a@example.com", CAFile: "/nonexistent"},
	} {
		if _, err := NewSMTP(c); err == nil {
			t.Error(name)
		}
	}
	empty := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSMTP(SMTP{Host: "h", From: "a@example.com", CAFile: empty}); err == nil {
		t.Error("empty ca file")
	}
	for tlsMode, port := range map[string]int{"": 587, TLSImplicit: 465} {
		s, err := NewSMTP(SMTP{Host: "h", From: "a@example.com", TLS: tlsMode})
		if err != nil || s.(*smtpSender).cfg.Port != port {
			t.Error(tlsMode, err)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	good := SMTP{Host: "mail.example.com", From: "Desk <desk@example.com>", Username: "u", Password: "file:/p"}
	if err := (&Config{Locales: []string{"fr"}, Admins: []string{"a@example.com"}, SMTP: &good}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&Config{SMTP: &SMTP{Host: "::1", From: "a@example.com"}}).Validate(); err != nil {
		t.Error(err)
	}
	with := func(edit func(*SMTP)) *Config {
		s := good
		edit(&s)
		return &Config{SMTP: &s}
	}
	for name, c := range map[string]*Config{
		"language":             {Locales: []string{"xx"}},
		"admin":                {Admins: []string{"A <a@example.com>"}},
		"no host":              with(func(s *SMTP) { s.Host = "" }),
		"port in host":         with(func(s *SMTP) { s.Host = "mail:25" }),
		"port":                 with(func(s *SMTP) { s.Port = 70000 }),
		"from":                 with(func(s *SMTP) { s.From = "desk" }),
		"tls":                  with(func(s *SMTP) { s.TLS = "maybe" }),
		"password alone":       with(func(s *SMTP) { s.Username = "" }),
		"pasted password":      with(func(s *SMTP) { s.Password = "hunter2" }),
		"credentials in clear": with(func(s *SMTP) { s.TLS = TLSNone }),
	} {
		err := c.Validate()
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Error(name, err)
		}
	}
}
