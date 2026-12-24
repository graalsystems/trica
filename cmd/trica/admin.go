package main

import (
	"context"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/pki"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/transport"
	"github.com/graalsystems/trica/internal/wiring"
)

// The administration commands mint the first credentials of a deployment:
// whoever can run them has database access, which already is everything
// (docs/reference/security.md). The secret of a created token or enrolment
// token goes to stdout and nowhere else: not to the log, not to an error.

const adminUsage = `usage:
  trica token create --name N --owner SUBJECT --roles R1,R2 --scopes read|write|admin|desk
                     [--types T1,T2] [--sites S1,S2] [--source KIND:NAME] [--expires 720h] [--config FILE]
  trica token list   [--config FILE]
  trica token revoke --id N [--config FILE]
  trica enrol create --binding KIND:NAME [--ttl 24h] [--config FILE]
  trica enrol create --prefix KIND [--ttl 24h] [--config FILE]   (class token, ADR 0035)
  trica enrol list   [--binding KIND:NAME] [--all] [--config FILE]   (certificates issued)
  trica enrol revoke --id HEX [--config FILE]                        (a token)
  trica enrol revoke --binding KIND:NAME [--reason TEXT] [--config FILE]   (every certificate)
  trica enrol revoke --serial HEX [--reason TEXT] [--config FILE]          (one certificate)
  trica enrol ca [--config FILE]   (the public CA certificate, PEM; no database)`

// tokenFlags holds the flags of "trica token"; the pointers of an action's
// flags are nil for the others.
type tokenFlags struct {
	name, owner, roles, scopes, types, sites *string
	source                                   *string
	expires                                  *time.Duration
	id                                       *int64
}

// runToken is "trica token create|list|revoke".
func runToken(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, adminUsage)
		return errors.New("token: want create, list or revoke")
	}
	action, args := args[0], args[1:]
	fs := flag.NewFlagSet("token "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", getenv("TRICA_CONFIG"), "configuration file (YAML)")
	var f tokenFlags
	switch action {
	case "create":
		f.name = fs.String("name", "", "token name (required)")
		f.owner = fs.String("owner", "", "subject of the user owning the token (required)")
		f.roles = fs.String("roles", "", "owner roles, comma separated, defined in the RBAC policy (required)")
		f.scopes = fs.String("scopes", "", "read, write or admin, comma separated; or desk alone, for an agent of the service desk (required)")
		f.types = fs.String("types", "", "restrict the token to these object types")
		f.sites = fs.String("sites", "", "restrict the token to these sites")
		f.source = fs.String("source", "", "source its batches are attributed to, e.g. arista:sw-a1 (default: api:token-<id>)")
		f.expires = fs.Duration("expires", 0, "validity, e.g. 720h (default: no expiry)")
	case "revoke":
		f.id = fs.Int64("id", 0, "id of the token to revoke (required)")
	case "list":
	default:
		fmt.Fprintln(stderr, adminUsage)
		return fmt.Errorf("token: unknown action %q", action)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("token %s: unexpected argument %q", action, fs.Arg(0))
	}
	// Validate before touching the database: a typo must not need a connection.
	switch action {
	case "create":
		if *f.expires < 0 {
			return errors.New("token create: --expires must be positive")
		}
		if *f.name == "" || *f.owner == "" || *f.roles == "" || *f.scopes == "" {
			return errors.New("token create: --name, --owner, --roles and --scopes are required")
		}
		if *f.source != "" {
			if err := auth.ValidTokenSource(*f.source); err != nil {
				return fmt.Errorf("token create: %w", err)
			}
		}
	case "revoke":
		if *f.id <= 0 {
			return errors.New("token revoke: --id is required")
		}
	}
	cfg, err := server.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	pol, err := wiring.Policy(cfg)
	if err != nil {
		return err
	}
	st, err := openConfigStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ts := &auth.TokenStore{Store: st, Policy: pol}

	switch action {
	case "create":
		return tokenCreate(ctx, ts, pol, tokenArgs{
			name: *f.name, owner: *f.owner, roles: splitList(*f.roles), scopes: splitList(*f.scopes),
			types: splitList(*f.types), sites: splitList(*f.sites), source: *f.source, expires: *f.expires,
		}, stdout, stderr)
	case "revoke":
		// Revoke marks revoked_at; the row stays (it is the audit trail).
		if err := ts.Revoke(ctx, *f.id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("token revoke: no active token %d (unknown or already revoked)", *f.id)
			}
			return err
		}
		fmt.Fprintf(stderr, "token %d revoked\n", *f.id)
		return nil
	}
	return tokenList(ctx, ts, stdout)
}

type tokenArgs struct {
	name, owner, source         string
	roles, scopes, types, sites []string
	expires                     time.Duration
}

func tokenCreate(ctx context.Context, ts *auth.TokenStore, pol *auth.Policy, a tokenArgs, stdout, stderr io.Writer) error {
	known := pol.RoleNames()
	for _, r := range a.roles {
		if !slices.Contains(known, r) {
			return fmt.Errorf("token create: role %q is not in the RBAC policy (known: %s)", r, strings.Join(known, ", "))
		}
	}
	p := auth.CreateParams{Name: a.name, Scopes: a.scopes, Types: a.types, Sites: a.sites, Source: a.source}
	if a.expires > 0 {
		t := time.Now().UTC().Add(a.expires)
		p.ExpiresAt = &t
	}
	owner := &auth.Principal{Subject: "user:" + strings.TrimPrefix(a.owner, "user:"), Kind: auth.KindUser, Roles: a.roles}
	secret, tok, err := ts.Create(ctx, owner, p)
	if err != nil {
		return fmt.Errorf("token create: %w", err)
	}
	// Metadata on stderr, the secret alone on stdout: the output can be piped.
	fmt.Fprintf(stderr, "token %d %q created for %s: scopes %s, roles %s", tok.ID, tok.Name, tok.CreatedBy,
		strings.Join(tok.Scopes, ","), strings.Join(tok.Roles, ","))
	if tok.Source != "" {
		fmt.Fprintf(stderr, ", source %s", tok.Source)
	}
	if tok.ExpiresAt != nil {
		fmt.Fprintf(stderr, ", expires %s", tok.ExpiresAt.Format(time.RFC3339))
	}
	fmt.Fprintln(stderr, "\nthe token is shown once, on stdout: store it now")
	fmt.Fprintln(stdout, secret)
	return nil
}

func tokenList(ctx context.Context, ts *auth.TokenStore, stdout io.Writer) error {
	toks, err := ts.List(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tOWNER\tROLES\tSCOPES\tTYPES\tSITES\tSOURCE\tCREATED\tEXPIRES\tLAST USED\tREVOKED")
	for _, t := range toks {
		src := t.Source
		if src == "" {
			src = "-"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Name, t.CreatedBy,
			joinOrDash(t.Roles), joinOrDash(t.Scopes), joinOrDash(t.Types), joinOrDash(t.Sites), src,
			t.CreatedAt.Format(time.RFC3339), timeOrDash(t.ExpiresAt), timeOrDash(t.LastUsed), timeOrDash(t.RevokedAt))
	}
	return w.Flush()
}

// enrolFlags holds the flags of "trica enrol"; the pointers of an action's
// flags are nil for the others.
type enrolFlags struct {
	binding, prefix, id, serial, reason *string
	ttl                                 *time.Duration
	all                                 *bool
}

// runEnrol is "trica enrol create|list|revoke|ca".
func runEnrol(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) > 0 && args[0] == "ca" {
		return runEnrolCA(args[1:], stdout, stderr, getenv)
	}
	if len(args) == 0 || (args[0] != "create" && args[0] != "list" && args[0] != "revoke") {
		fmt.Fprintln(stderr, adminUsage)
		return errors.New("enrol: want create, list, revoke or ca")
	}
	action, args := args[0], args[1:]
	fs := flag.NewFlagSet("enrol "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", getenv("TRICA_CONFIG"), "configuration file (YAML)")
	var f enrolFlags
	switch action {
	case "create":
		f.binding = fs.String("binding", "", "source the machine may report as, e.g. agent:host-01; the token works once")
		f.prefix = fs.String("prefix", "", "class token: each client names itself one segment below, e.g. agent for agent:<hostname>, once per name; the token works until it expires or is revoked")
		f.ttl = fs.Duration("ttl", transport.DefaultTokenTTL, "validity of the token")
	case "list":
		f.binding = fs.String("binding", "", "only the certificates of this identity, e.g. arista:sw-a1")
		f.all = fs.Bool("all", false, "include the expired certificates")
	case "revoke":
		f.id = fs.String("id", "", "revoke a token: its id, printed when it was created")
		f.binding = fs.String("binding", "", "revoke every certificate of this identity, e.g. arista:sw-a1")
		f.serial = fs.String("serial", "", "revoke one certificate: its serial, as listed by enrol list")
		f.reason = fs.String("reason", "", "why the certificates are revoked, kept with the revocation")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("enrol %s: unexpected argument %q", action, fs.Arg(0))
	}
	// Validate before touching the database.
	switch action {
	case "create":
		if err := checkEnrolCreate(*f.binding, *f.prefix, *f.ttl); err != nil {
			return err
		}
	case "list":
		if *f.binding != "" {
			if err := pki.ValidBinding(*f.binding); err != nil {
				return fmt.Errorf("enrol list: %w", err)
			}
		}
	case "revoke":
		if err := checkEnrolRevoke(*f.id, *f.binding, *f.serial, *f.reason); err != nil {
			return err
		}
	}
	cfg, err := server.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	st, err := openConfigStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	reg := transport.NewRegistry(st.Pool)
	switch action {
	case "list":
		return enrolList(ctx, reg, *f.binding, *f.all, stdout)
	case "revoke":
		switch {
		case *f.binding != "":
			return enrolRevokeBinding(ctx, reg, *f.binding, *f.reason, stderr)
		case *f.serial != "":
			return enrolRevokeSerial(ctx, reg, strings.ToLower(*f.serial), *f.reason, stderr)
		}
		return enrolRevokeToken(ctx, reg, *f.id, stderr)
	}
	return enrolCreate(ctx, cfg, reg, *f.binding, *f.prefix, *f.ttl, stdout, stderr)
}

func checkEnrolRevoke(id, binding, serial, reason string) error {
	n := 0
	for _, v := range []string{id, binding, serial} {
		if v != "" {
			n++
		}
	}
	switch {
	case n != 1:
		return errors.New("enrol revoke: give exactly one of --id (a token), --binding and --serial (certificates)")
	case id != "" && reason != "":
		return errors.New("enrol revoke: --reason goes with --binding or --serial")
	case binding != "":
		if err := pki.ValidBinding(binding); err != nil {
			return fmt.Errorf("enrol revoke: %w", err)
		}
	}
	return nil
}

func enrolRevokeToken(ctx context.Context, reg *transport.Registry, id string, stderr io.Writer) error {
	found, err := reg.RevokeEnrolmentToken(ctx, id)
	if err != nil {
		return fmt.Errorf("enrol revoke: %w", err)
	}
	if !found {
		return fmt.Errorf("enrol revoke: no usable token with id %s (unknown, used, expired or already revoked)", id)
	}
	fmt.Fprintf(stderr, "enrolment token %s revoked; the certificates it minted are not: revoke those by binding\n", id)
	return nil
}

// tokensStay reminds the operator that revoking certificates is not enough
// against someone who still holds a token.
const tokensStay = "enrolment tokens not used yet, class tokens included, still work: revoke them with trica enrol revoke --id" //nolint:gosec // a reminder printed to the operator, no credential

func enrolRevokeBinding(ctx context.Context, reg *transport.Registry, binding, reason string, stderr io.Writer) error {
	n, err := reg.RevokeBinding(ctx, binding, reason)
	if err != nil {
		return fmt.Errorf("enrol revoke: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("enrol revoke: no certificate to revoke for %s (none issued, expired or already revoked; see trica enrol list)", binding)
	}
	fmt.Fprintf(stderr, "%d certificate(s) of %s revoked: refused from the next request on\n%s\n", n, binding, tokensStay)
	return nil
}

func enrolRevokeSerial(ctx context.Context, reg *transport.Registry, serial, reason string, stderr io.Writer) error {
	certs, err := reg.Certificates(ctx)
	if err != nil {
		return fmt.Errorf("enrol revoke: %w", err)
	}
	i := slices.IndexFunc(certs, func(c transport.Certificate) bool { return c.Serial == serial })
	if i < 0 {
		return fmt.Errorf("enrol revoke: no certificate with serial %s was issued here (see trica enrol list)", serial)
	}
	if certs[i].RevokedAt != nil {
		return fmt.Errorf("enrol revoke: certificate %s is already revoked", serial)
	}
	if err := reg.Revoke(ctx, serial, reason); err != nil {
		return fmt.Errorf("enrol revoke: %w", err)
	}
	binding := certs[i].Binding
	fmt.Fprintf(stderr, "certificate %s of %s revoked: refused from the next request on\n", serial, binding)
	// Listed again: a renewal may have happened until the revocation.
	if certs, err = reg.Certificates(ctx); err != nil {
		return fmt.Errorf("enrol revoke: %w", err)
	}
	others := 0
	for _, c := range certs {
		if c.Binding == binding && c.RevokedAt == nil && c.NotAfter.After(time.Now()) {
			others++
		}
	}
	if others > 0 {
		fmt.Fprintf(stderr, "warning: %d other certificate(s) of %s are still valid; revoke them all with trica enrol revoke --binding %s\n", others, binding, binding)
	}
	fmt.Fprintln(stderr, tokensStay)
	return nil
}

func enrolList(ctx context.Context, reg *transport.Registry, binding string, all bool, stdout io.Writer) error {
	certs, err := reg.Certificates(ctx)
	if err != nil {
		return fmt.Errorf("enrol list: %w", err)
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TARGET\tSERIAL\tISSUED\tEXPIRES\tREVOKED\tREASON")
	now := time.Now()
	for _, c := range certs {
		if (binding != "" && c.Binding != binding) || (!all && !c.NotAfter.After(now)) {
			continue
		}
		reason := c.Reason
		if reason == "" {
			reason = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Binding, c.Serial, c.IssuedAt.UTC().Format(time.RFC3339),
			c.NotAfter.UTC().Format(time.RFC3339), timeOrDash(c.RevokedAt), reason)
	}
	return w.Flush()
}

func enrolCreate(ctx context.Context, cfg *server.Config, reg *transport.Registry, binding, prefix string, ttl time.Duration, stdout, stderr io.Writer) error {
	var token string
	var err error
	if prefix != "" {
		token, err = reg.NewClassEnrolmentToken(ctx, prefix, ttl)
	} else {
		token, err = reg.NewEnrolmentToken(ctx, binding, ttl)
	}
	if err != nil {
		return fmt.Errorf("enrol create: %w", err)
	}
	if prefix != "" {
		fmt.Fprintf(stderr, "class enrolment token %s for %s:<name>, valid %s, once per name not enrolled yet; revoke it with trica enrol revoke --id %s\n",
			transport.TokenID(token), prefix, ttl, transport.TokenID(token))
	} else {
		fmt.Fprintf(stderr, "enrolment token %s for %s, valid %s, usable once\n", transport.TokenID(token), binding, ttl)
	}
	if t := cfg.Transport; t.Addr != "" {
		fmt.Fprintf(stderr, "the client dials %s (server certificate hosts: %s)\n", t.Addr, strings.Join(t.Hosts, ", "))
		fmt.Fprintf(stderr, "the client needs the CA certificate: %s on the server (public, hand it over with the token)\n",
			filepath.Join(t.CADir, pki.CACertFile))
	} else {
		fmt.Fprintln(stderr, "warning: transport.addr is not set in this configuration: no server accepts an enrolment yet")
	}
	fmt.Fprintln(stdout, token)
	return nil
}

// runEnrolCA is "trica enrol ca": it prints the transport's CA certificate,
// which a client is handed out of band. It reads ca.pem only, never creates a
// CA and needs no database; the server image is distroless, so there is no
// shell or cat to read the file with. The output is re-encoded from the parsed
// certificate: nothing else the file may hold (a key) reaches stdout.
func runEnrolCA(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("enrol ca", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", getenv("TRICA_CONFIG"), "configuration file (YAML)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("enrol ca: unexpected argument %q", fs.Arg(0))
	}
	cfg, err := server.LoadConfig(*cfgPath)
	if err != nil {
		return err
	}
	if cfg.Transport.CADir == "" {
		return errors.New("enrol ca: transport.ca_dir is not set in this configuration")
	}
	path := filepath.Join(cfg.Transport.CADir, pki.CACertFile)
	raw, err := os.ReadFile(path) //nolint:gosec // the operator names the CA directory
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("enrol ca: %s does not exist: the server creates the CA when it first starts the transport", path)
	}
	if err != nil {
		return fmt.Errorf("enrol ca: %w", err)
	}
	cert, err := pki.ParseCertPEM(raw)
	if err != nil {
		return fmt.Errorf("enrol ca: %s: %w", path, err)
	}
	if !cert.IsCA {
		return fmt.Errorf("enrol ca: %s is not a CA certificate", path)
	}
	return pem.Encode(stdout, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

// checkEnrolCreate checks the flags of "enrol create" before the database is
// opened: exactly one of a binding and a prefix, each valid, a positive ttl.
func checkEnrolCreate(binding, prefix string, ttl time.Duration) error {
	switch {
	case binding == "" && prefix == "":
		return errors.New("enrol create: --binding or --prefix is required")
	case binding != "" && prefix != "":
		return errors.New("enrol create: --binding and --prefix exclude each other")
	case prefix != "":
		if err := pki.ValidPrefix(prefix); err != nil {
			return err
		}
	default:
		if err := pki.ValidBinding(binding); err != nil {
			return err
		}
	}
	if ttl <= 0 {
		return errors.New("enrol create: --ttl must be positive")
	}
	return nil
}

func openConfigStore(ctx context.Context, cfg *server.Config) (*store.Store, error) {
	url, err := cfg.DatabaseURL()
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, url)
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func joinOrDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ",")
}

func timeOrDash(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format(time.RFC3339)
}
