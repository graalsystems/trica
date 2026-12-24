package wiring

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/desk/notify"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/testdb"
)

// The worker is woken by what is queued, and one replica at a time acts.
func TestOneReplicaRunsTheDeskWorker(t *testing.T) {
	st := testdb.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s := &desk.Store{DB: st}
	if _, err := (&desk.Loader{Store: s, Dir: "../../docs/examples/desk", Audit: &audit.Log{Store: st}}).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	smtp, err := notify.NewFakeSMTP(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = smtp.Close() })
	saved := deskInterval
	deskInterval = 50 * time.Millisecond
	t.Cleanup(func() { deskInterval = saved })

	w := New(&server.Config{Desk: &desk.Config{PublicURL: "https://desk.example.com", Notify: &notify.Config{
		SMTP: &notify.SMTP{Host: "127.0.0.1", Port: smtp.Port(), TLS: notify.TLSNone, From: "desk@example.com"},
	}}}, "test")
	d := server.Deps{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: prometheus.NewRegistry()}

	// Another replica holds the lock.
	other, err := st.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	if _, err := other.Exec(ctx, `SELECT pg_advisory_lock($1)`, deskLockKey); err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	m := newDeskWorkerMetrics(reg)
	value := func(name string) float64 {
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range families {
			if f.GetName() == name {
				return f.GetMetric()[0].GetCounter().GetValue() + f.GetMetric()[0].GetGauge().GetValue()
			}
		}
		t.Fatalf("no metric %s", name)
		return 0
	}
	worker, err := w.deskWorker(d, m)
	if err != nil {
		t.Fatal(err)
	}
	p := &auth.Principal{Subject: "user:a", Kind: auth.KindUser, Email: "some.one@example.com", Interactive: true}
	if _, _, err := worker.Engine.File(ctx, desk.Submission{Type: "standard-hardware", Via: desk.ViaPortal,
		Answers: map[string]any{"item": "screen", "reason": "replacement", "entity": "fr"}}, p); err != nil {
		t.Fatal(err)
	}
	w.deskPass(ctx, d, worker, m)
	if value("trica_desk_worker_skipped_total") != 1 || value("trica_desk_worker_passes_total") != 0 || len(smtp.Received()) != 0 {
		t.Fatal("acted without the lock")
	}
	w.deskPass(ctx, d, worker, m)
	if value("trica_desk_outbox_pending") != 0 {
		t.Error("measured without the lock")
	}

	run, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.runDeskWorker(run, d) }()
	time.Sleep(200 * time.Millisecond)
	if len(smtp.Received()) != 0 {
		t.Fatal("sent without the lock")
	}
	if _, err := other.Exec(ctx, `SELECT pg_advisory_unlock($1)`, deskLockKey); err != nil {
		t.Fatal(err)
	}
	for len(smtp.Received()) < 2 && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil || len(smtp.Received()) != 2 {
		t.Fatal(err, len(smtp.Received()))
	}
}

func TestDeskWorkerRefusesAMailServerItCannotUse(t *testing.T) {
	w := New(&server.Config{Desk: &desk.Config{Notify: &notify.Config{
		SMTP: &notify.SMTP{Host: "h", From: "desk@example.com", CAFile: "/nonexistent"},
	}}}, "test")
	d := server.Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: prometheus.NewRegistry()}
	if err := w.runDeskWorker(context.Background(), d); err == nil {
		t.Error("started")
	}
}
