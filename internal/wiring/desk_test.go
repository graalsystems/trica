package wiring_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/wiring"
)

func deskYAML(dir string) string {
	return `auth: {oidc: {issuer: "https://127.0.0.1:1", audience: [trica], interactive_clients: [web]}}
desk: {definitions_dir: ` + dir + `}`
}

// metric waits until /metrics holds the line.
func (r *rig) metric(line string) {
	r.t.Helper()
	deadline := time.Now().Add(patience)
	for {
		_, body := r.do("GET", "/metrics", "", "")
		if strings.Contains(body, "\n"+line+"\n") {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("no metric %q", line)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A server with a desk block activates its definitions when it starts; a directory that
// does not pass the validator changes nothing and does not stop it (ADR 0074).
func TestServerActivatesTheDeskDefinitions(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(mustRead(t, "../../docs/examples/desk/"+name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, deskYAML(dir))
	r.metric("trica_desk_definitions_revision 1")
	r.metric(`trica_desk_definitions_refused_total{reason="invalid"} 0`)

	if err := os.WriteFile(filepath.Join(dir, "groups.yaml"), []byte("not: definitions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.start(deskYAML(dir))
	r.metric(`trica_desk_definitions_refused_total{reason="invalid"} 1`)
	r.metric("trica_desk_definitions_revision 1")

	st, err := store.Open(context.Background(), r.url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE action = 'desk.definitions.activate' AND actor = 'system:desk'`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestNoDeskBlockNoDeskComponent(t *testing.T) {
	names := func(cfg *server.Config) []string {
		var out []string
		for _, c := range wiring.New(cfg, "test").Components() {
			out = append(out, c.Name)
		}
		return out
	}
	load := func(yaml string) *server.Config {
		cfg, err := server.LoadConfig(writeFile(t, "trica.yaml", "database: {url_file: /dev/null}\n"+yaml))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if got := names(load("")); slices.Contains(got, "desk") {
		t.Error(got)
	}
	if got := names(load(deskYAML("/etc/desk"))); !slices.Contains(got, "desk") {
		t.Error(got)
	}
}

// An activation moves the lines that await approval to who may decide them now, in the
// server as it is wired.
func TestActivationReassessesTheApprovalLines(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		write(name, mustRead(t, "../../docs/examples/desk/"+name))
	}
	r := newRig(t, deskYAML(dir))
	r.metric("trica_desk_definitions_revision 1")

	ctx := context.Background()
	st, err := store.Open(ctx, r.url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := &desk.Engine{Store: &desk.Store{DB: st}}
	ticket, _, err := e.File(ctx, desk.Submission{Type: "standard-hardware", Via: desk.ViaPortal,
		Answers: map[string]any{"item": "screen", "reason": "change", "entity": "fr"}},
		&auth.Principal{Subject: "user:x", Kind: auth.KindUser, Email: "some.one@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	holder := func() string {
		lines, err := e.Store.Approvals(ctx, ticket.ID)
		if err != nil || len(lines) != 1 {
			t.Fatal(lines, err)
		}
		return lines[0].Holder
	}
	if h := holder(); h != "purchasing-under-500" {
		t.Fatal(h)
	}

	// Its members are replaced by the requester, so the line moves to its fallback.
	groups := mustRead(t, "../../docs/examples/desk/groups.yaml")
	groups = strings.Replace(groups, "revision: 1", "revision: 2", 1)
	groups = strings.Replace(groups, "members: [admin.one@example.com, buyer.one@example.com]", "members: [some.one@example.com]", 1)
	write("groups.yaml", groups)
	r.start(deskYAML(dir))
	r.metric("trica_desk_definitions_revision 2")
	if h := holder(); h != "purchasing" {
		t.Errorf("held by %q after the activation", h)
	}
}
