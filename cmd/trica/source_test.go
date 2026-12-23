package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/pkg/sdk"
)

// reported applies one run of source, ago in the past, with one object.
func (e *adminEnv) reported(source string, ago, interval, timeout time.Duration) {
	e.t.Helper()
	at := time.Now().Add(-ago)
	engine := &reconcile.Engine{Store: e.st, Now: func() time.Time { return at }, Schema: schema.Builtin}
	b := sdk.NewBatch(source, sdk.ScopePartial)
	b.ObservedAt = at
	b.Object("d", "device").Identify("serial", "SN-"+source).Set("name", "d-"+source)
	b.Health = &sdk.Health{Target: "t", Collector: "arista", OK: true, Interval: interval, Timeout: timeout}
	if _, err := engine.Apply(context.Background(), b, "", ""); err != nil {
		e.t.Fatal(err)
	}
}

func (e *adminEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.st.Pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestSourceRetire(t *testing.T) {
	e := newAdminEnv(t)
	e.reported("arista:gone", time.Hour, time.Minute, 10*time.Second)
	e.reported("arista:live", time.Minute, time.Minute, 10*time.Second) // under the floor
	e.reported("arista:slow", 2*time.Hour, time.Hour, time.Minute)      // within three intervals
	e.reported("agent:quiet", 23*time.Hour, 0, 0)
	e.reported("agent:old", 25*time.Hour, 0, 0)
	health := func(source string) int {
		return e.count(`SELECT count(*) FROM source_health WHERE source = $1`, source)
	}
	inventory := func() string {
		var s string
		if err := e.st.Pool.QueryRow(context.Background(), `SELECT
			(SELECT string_agg(o::text, ';' ORDER BY o.id) FROM objects o) ||
			(SELECT string_agg(c::text, ';' ORDER BY c::text) FROM claims c)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := inventory()

	for _, source := range []string{"arista:live", "arista:slow", "agent:quiet"} {
		if _, _, err := e.run("source", "retire", source); err == nil || !strings.Contains(err.Error(), "still active") {
			t.Errorf("%s: %v", source, err)
		}
		if health(source) != 1 {
			t.Errorf("%s: refused, but its health record is gone", source)
		}
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action = 'source.retire'`); n != 0 {
		t.Errorf("%d audit entries for refusals", n)
	}

	// The source before the flags, then after them.
	_, stderr, err := e.run("source", "retire", "arista:gone", "--reason", "replaced")
	if err != nil || !strings.Contains(stderr, "arista:gone retired") || strings.Contains(stderr, "certificate") {
		t.Fatalf("retire: %v %q", err, stderr)
	}
	if _, _, err := e.run("source", "retire", "--reason", "decommissioned", "agent:old"); err != nil {
		t.Fatal(err)
	}
	if health("arista:gone") != 0 || health("agent:old") != 0 || health("arista:live") != 1 {
		t.Error("wrong health records removed")
	}
	if inventory() != before {
		t.Error("retiring a source changed the inventory")
	}

	var actor, target, reason string
	if err := e.st.Pool.QueryRow(context.Background(), `SELECT actor, target, details->>'reason' FROM audit_log
		WHERE action = 'source.retire' ORDER BY id LIMIT 1`).Scan(&actor, &target, &reason); err != nil {
		t.Fatal(err)
	}
	if actor != "cli" || target != "arista:gone" || reason != "replaced" {
		t.Errorf("audit entry: %s %s %s", actor, target, reason)
	}
	if res, err := (&audit.Log{Store: e.st}).Verify(context.Background()); err != nil || !res.Intact() || res.Entries != 2 {
		t.Errorf("audit chain: %+v %v", res, err)
	}

	if _, _, err := e.run("source", "retire", "arista:gone"); err == nil || !strings.Contains(err.Error(), "no health record") {
		t.Errorf("second time: %v", err)
	}
}

// The removal and its audit entry are one transaction.
func TestSourceRetireNeedsItsAuditEntry(t *testing.T) {
	e := newAdminEnv(t)
	e.reported("arista:gone", time.Hour, time.Minute, 0)
	if _, err := e.st.Pool.Exec(context.Background(),
		`ALTER TABLE audit_log ADD CONSTRAINT refuse CHECK (action <> 'source.retire')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.run("source", "retire", "arista:gone"); err == nil {
		t.Fatal("retired without an audit entry")
	}
	if e.count(`SELECT count(*) FROM source_health`) != 1 {
		t.Error("the health record was removed without its audit entry")
	}
}

func TestSourceRetireServerTarget(t *testing.T) {
	e := newAdminEnv(t)
	e.reported("arista:sw-a1", time.Hour, time.Minute, 0)
	dir := t.TempDir()
	secret := filepath.Join(dir, "pw")
	targets := filepath.Join(dir, "targets.yaml")
	cfg := filepath.Join(dir, "trica.yaml")
	for file, content := range map[string]string{
		secret:  "x",
		targets: fmt.Sprintf("targets:\n  - {kind: arista, name: sw-a1, address: 192.0.2.1, username: u, password: \"file:%s\"}\n", secret),
		cfg:     fmt.Sprintf("collect:\n  targets_file: %s\n", targets),
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.cfg = cfg
	if _, _, err := e.run("source", "retire", "arista:sw-a1"); err == nil || !strings.Contains(err.Error(), "is a target of") {
		t.Fatalf("configured target: %v", err)
	}
	if e.count(`SELECT count(*) FROM source_health`) != 1 {
		t.Error("the health record of a configured target was removed")
	}
}

func TestSourceRetireWarnsOfCertificates(t *testing.T) {
	e := newAdminEnv(t)
	e.reported("arista:sw-a1", time.Hour, time.Minute, 0)
	if _, err := e.st.Pool.Exec(context.Background(), `INSERT INTO issued_certs (serial, binding, not_before, not_after, issued_at)
		VALUES ('a1', 'arista:sw-a1', now(), now() + interval '1 day', now()),
		       ('a2', 'arista:sw-a', now(), now() + interval '1 day', now())`); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := e.run("source", "retire", "arista:sw-a1")
	if err != nil || !strings.Contains(stderr, "still valid for arista:sw-a1:") {
		t.Fatalf("retire: %v %q", err, stderr)
	}
}

func TestSourceUsage(t *testing.T) {
	e := &adminEnv{t: t}
	for _, args := range [][]string{{"source"}, {"source", "list"}, {"source", "retire"}, {"source", "retire", "a:b", "c:d"}} {
		if _, stderr, err := e.run(args...); err == nil || !strings.Contains(stderr, "trica source retire") {
			t.Errorf("%v: %v %q", args, err, stderr)
		}
	}
}
