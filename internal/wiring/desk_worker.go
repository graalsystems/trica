package wiring

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/desk/notify"
	"github.com/graalsystems/trica/internal/server"
)

// deskLockKey is the advisory lock that makes the desk's worker a singleton across
// replicas (ADR 0082).
const deskLockKey = 7426205

// deskInterval is the longest the worker sleeps: what a transaction queues wakes it
// sooner. A test shortens it.
var deskInterval = 30 * time.Second

type deskWorkerMetrics struct {
	passes, errors, skipped prometheus.Counter
	lastSuccess             prometheus.Gauge
	deliveries              *prometheus.CounterVec
	pending, oldest         prometheus.Gauge
	blocked                 prometheus.Gauge
}

func newDeskWorkerMetrics(reg prometheus.Registerer) *deskWorkerMetrics {
	counter := func(name, help string) prometheus.Counter {
		return prometheus.NewCounter(prometheus.CounterOpts{Name: name, Help: help})
	}
	gauge := func(name, help string) prometheus.Gauge {
		return prometheus.NewGauge(prometheus.GaugeOpts{Name: name, Help: help})
	}
	m := &deskWorkerMetrics{
		passes:      counter("trica_desk_worker_passes_total", "Passes of the desk worker on this replica."),
		errors:      counter("trica_desk_worker_errors_total", "Passes of the desk worker that met an error."),
		skipped:     counter("trica_desk_worker_skipped_total", "Passes skipped because another replica held the lock."),
		lastSuccess: gauge("trica_desk_worker_last_success_timestamp_seconds", "Unix time of the last pass without error."),
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "trica_desk_outbox_deliveries_total",
			Help: "Delivery attempts of the desk's outbox; result is sent, retried or dead (given up).",
		}, []string{"channel", "result"}),
		pending: gauge("trica_desk_outbox_pending", "Messages of the desk waiting to be delivered."),
		oldest:  gauge("trica_desk_outbox_oldest_pending_seconds", "Age of the oldest message waiting to be delivered; 0: none."),
		blocked: gauge("trica_desk_approvals_blocked", "Approval lines that nobody is eligible to decide."),
	}
	for _, r := range []string{"sent", "retried", "dead"} {
		m.deliveries.WithLabelValues("email", r)
		m.deliveries.WithLabelValues("webhook", r)
	}
	reg.MustRegister(m.passes, m.errors, m.skipped, m.lastSuccess, m.deliveries, m.pending, m.oldest, m.blocked)
	return m
}

// deskWorker builds the worker from the configuration.
func (w *Wiring) deskWorker(d server.Deps, m *deskWorkerMetrics) (*desk.Worker, error) {
	cfg := w.cfg.Desk
	out := &desk.Worker{
		Engine: &desk.Engine{Store: &desk.Store{DB: d.Store}}, PublicURL: cfg.PublicURL, Log: d.Log,
		Observe: func(channel, result string) { m.deliveries.WithLabelValues(channel, result).Inc() },
	}
	for _, h := range cfg.Webhooks {
		p, err := notify.NewPoster(h)
		if err != nil {
			return nil, err
		}
		out.Webhooks = append(out.Webhooks, p)
	}
	if n := cfg.Notify; n != nil {
		out.Locales, out.Admins = n.Locales, n.Admins
		if n.SMTP != nil {
			sender, err := notify.NewSMTP(*n.SMTP)
			if err != nil {
				return nil, err
			}
			out.Mail = sender
		}
	}
	return out, nil
}

// runDeskWorker runs the timers of the desk and delivers its outbox (ADR 0082), when a
// transaction queues something and at least every deskInterval. A failed pass is logged,
// counted and tried again: it does not stop the server.
func (w *Wiring) runDeskWorker(ctx context.Context, d server.Deps) error {
	m := newDeskWorkerMetrics(d.Metrics)
	worker, err := w.deskWorker(d, m)
	if err != nil {
		return err
	}
	if worker.Mail == nil {
		d.Log.Warn("desk.notify.smtp is not set: the desk sends no mail")
	}
	wake := make(chan struct{}, 1)
	listening := make(chan struct{})
	go func() {
		defer close(listening)
		_ = d.Store.Listen(ctx, desk.OutboxChannel, func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		}, d.Log)
	}()
	defer func() { <-listening }()
	t := time.NewTicker(deskInterval)
	defer t.Stop()
	for {
		w.deskPass(ctx, d, worker, m)
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-t.C:
		}
	}
}

// deskPass is one pass of the worker, on the replica that gets the lock.
func (w *Wiring) deskPass(ctx context.Context, d server.Deps, worker *desk.Worker, m *deskWorkerMetrics) {
	failed := func(what string, err error) {
		if ctx.Err() == nil {
			m.errors.Inc()
			logFailure(d.Log, what, err)
		}
	}
	// The lock lives on one connection for the pass, as the deducer's does.
	conn, err := d.Store.Pool.Acquire(ctx)
	if err != nil {
		failed("desk worker: no database connection", err)
		return
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, deskLockKey).Scan(&got); err != nil {
		failed("desk worker: lock", err)
		return
	}
	if !got {
		m.skipped.Inc()
		return
	}
	defer func() {
		// Not the pass's context: the lock must be released on shutdown too.
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, deskLockKey)
	}()

	m.passes.Inc()
	passErr := worker.Pass(ctx)
	pending, blocked, oldest, err := worker.Engine.Store.Backlog(ctx)
	if err == nil {
		m.pending.Set(float64(pending))
		m.blocked.Set(float64(blocked))
		m.oldest.Set(oldest.Seconds())
	}
	if passErr != nil || err != nil {
		if passErr == nil {
			passErr = err
		}
		failed("desk worker", passErr)
		return
	}
	m.lastSuccess.SetToCurrentTime()
}
