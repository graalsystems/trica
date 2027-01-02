package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/desk/provider/glpi"
)

const glpiMockUse = `usage: trica glpi-mock serve [flags]   serve a double of the legacy REST API of GLPI
       trica glpi-mock cert [flags]    print the certificate serve presents (PEM)

A test double, for an installation that tries its hand-offs without a provider:
everything is held in memory and lost at restart. It serves the API under
/apirest.php/ over TLS, an admin plane under /__admin/ (with --admin-token) and
/healthz. Never point it at real data.`

// names is a repeatable flag.
type names []string

func (n *names) String() string     { return strings.Join(*n, ",") }
func (n *names) Set(v string) error { *n = append(*n, v); return nil }

// runGLPIMock is `trica glpi-mock serve|cert`.
func runGLPIMock(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	usageError := func() error {
		fmt.Fprintln(stderr, glpiMockUse)
		return errors.New("usage: trica glpi-mock serve|cert")
	}
	if len(args) == 0 || (args[0] != "serve" && args[0] != "cert") {
		return usageError()
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet("glpi-mock "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var tlsNames names
	fs.Var(&tlsNames, "tls-name", "DNS name or address the certificate is for (repeatable; default localhost and 127.0.0.1)")
	seedRef := fs.String("tls-seed", "", "reference (file: or env:) of the seed the certificate is derived from; empty: a public seed, for a try on one machine")
	addr := fs.String("addr", ":8443", "address to listen on")
	appRef := fs.String("app-token", "", "reference (file: or env:) of the application token accepted; empty: "+glpi.FakeAppToken)
	userRef := fs.String("user-token", "", "reference (file: or env:) of the user token accepted; empty: "+glpi.FakeUserToken)
	adminRef := fs.String("admin-token", "", "reference (file: or env:) of the token of the admin plane (X-Mock-Admin-Token); empty: no admin plane")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageError()
	}
	if len(tlsNames) == 0 {
		tlsNames = names{"localhost", "127.0.0.1"}
	}
	resolve := func(flagName, ref, def string) (string, error) {
		if ref == "" {
			return def, nil
		}
		v, err := collect.Secret(ref).Resolve()
		if err != nil {
			return "", fmt.Errorf("--%s: %w", flagName, err)
		}
		if v == "" {
			return "", fmt.Errorf("--%s: empty value", flagName)
		}
		return v, nil
	}
	seed, err := resolve("tls-seed", *seedRef, glpi.MockDefaultSeed)
	if err != nil {
		return err
	}
	cert, certPEM, err := glpi.MockCertificate(seed, tlsNames)
	if err != nil {
		return err
	}
	if cmd == "cert" {
		_, err := stdout.Write(certPEM)
		return err
	}
	var opts glpi.MockOptions
	if opts.AppToken, err = resolve("app-token", *appRef, ""); err != nil {
		return err
	}
	if opts.UserToken, err = resolve("user-token", *userRef, ""); err != nil {
		return err
	}
	if opts.AdminToken, err = resolve("admin-token", *adminRef, ""); err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	return serveGLPIMock(ctx, ln, cert, opts, stderr)
}

// serveGLPIMock serves on ln until ctx ends.
func serveGLPIMock(ctx context.Context, ln net.Listener, cert tls.Certificate, opts glpi.MockOptions, stderr io.Writer) error {
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	mock := glpi.NewMock(opts)
	defer mock.Close()
	srv := &http.Server{
		Handler:           mock,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(ln, "", "") }()
	log.Info("glpi mock listening", "addr", ln.Addr().String(), "admin_plane", opts.AdminToken != "",
		"certificate_names", append(cert.Leaf.DNSNames, ipStrings(cert.Leaf.IPAddresses)...))
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	mock.Close() // releases the delayed requests before the shutdown waits for them
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func ipStrings(ips []net.IP) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}
