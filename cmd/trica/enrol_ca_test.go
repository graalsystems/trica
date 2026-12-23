package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/pki"
)

// "enrol ca" runs without a database: these tests set none.
func TestEnrolCA(t *testing.T) {
	dir := t.TempDir()
	caDir := filepath.Join(dir, "ca")
	ca, err := pki.LoadOrCreateCA(caDir, "test CA", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg := func(name, ca string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		body := fmt.Sprintf("transport:\n  addr: \"127.0.0.1:0\"\n  ca_dir: %s\n  hosts: [\"127.0.0.1\"]\n", ca)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ca2 := func(name string, content []byte) string {
		t.Helper()
		d := filepath.Join(dir, name)
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, pki.CACertFile), content, 0o600); err != nil {
			t.Fatal(err)
		}
		return d
	}
	enrol := func(args ...string) (string, error) {
		t.Helper()
		var out, errOut bytes.Buffer
		err := run(context.Background(), append([]string{"enrol", "ca"}, args...), nil, &out, &errOut, func(string) string { return "" })
		return out.String(), err
	}

	good := cfg("good.yaml", caDir)
	out, err := enrol("--config", good)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(ca.CertPEM()) {
		t.Fatalf("stdout is not the CA certificate:\n%s", out)
	}

	// A file holding the key after the certificate prints the certificate only.
	key, err := os.ReadFile(filepath.Join(caDir, "ca-key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	both := ca2("both", append(ca.CertPEM(), key...))
	out, err = enrol("--config", cfg("both.yaml", both))
	if err != nil {
		t.Fatal(err)
	}
	block, rest := pem.Decode([]byte(out))
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 || strings.Contains(out, "PRIVATE") {
		t.Fatalf("more than the certificate was printed:\n%s", out)
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(dir, "not-started")
	empty := filepath.Join(dir, "empty.yaml")
	if err := os.WriteFile(empty, []byte("log_level: info\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no CA yet", []string{"--config", cfg("missing.yaml", missing)}, "does not exist"},
		{"no transport", []string{"--config", empty}, "ca_dir is not set"},
		{"only a key", []string{"--config", cfg("key.yaml", ca2("key", key))}, "enrol ca"},
		{"an argument", []string{"--config", good, "extra"}, "unexpected argument"},
	} {
		out, err := enrol(c.args...)
		if err == nil || out != "" || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %q, %v", c.name, out, err)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("enrol ca created a CA directory: %v", err)
	}
}
