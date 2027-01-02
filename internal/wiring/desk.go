package wiring

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/deskapi"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/store"
)

// deskActor is who the audit log names for what a server does on its own at start.
const deskActor = "system:desk"

// deskRetry is the wait before the definitions are read again after a failure that is not
// about them (the database); a test shortens it.
var deskRetry = 10 * time.Second

type deskMetrics struct {
	refused  *prometheus.CounterVec
	revision prometheus.Gauge
}

func newDeskMetrics(reg prometheus.Registerer) *deskMetrics {
	m := &deskMetrics{
		refused: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "trica_desk_definitions_refused_total",
			Help: "Desk definitions that were refused and changed nothing; reason is invalid, stale or conflict.",
		}, []string{"reason"}),
		revision: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "trica_desk_definitions_revision",
			Help: "Revision of the desk definitions in force when this server last read them; 0: none.",
		}),
	}
	for _, r := range []string{desk.RefusedInvalid, desk.RefusedStale, desk.RefusedConflict} {
		m.refused.WithLabelValues(r)
	}
	reg.MustRegister(m.refused, m.revision)
	return m
}

// deskEngine is the engine of the desk of this server, built once.
func (w *Wiring) deskEngine(d server.Deps) *desk.Engine {
	w.deskOnce.Do(func() {
		w.desk = &desk.Engine{Store: &desk.Store{DB: d.Store}, AttachmentQuota: w.cfg.Desk.DailyQuota(), Log: d.Log}
	})
	return w.desk
}

// deskMetricsOf is the metrics of the desk of this server, registered once.
func (w *Wiring) deskMetricsOf(d server.Deps) *deskMetrics {
	w.deskMetricsOnce.Do(func() { w.deskMetrics = newDeskMetrics(d.Metrics) })
	return w.deskMetrics
}

// deskLoader activates the definitions of desk.definitions_dir, nil when there is none.
// Who holds the lines awaiting approval follows the groups, in the same transaction.
func (w *Wiring) deskLoader(d server.Deps, log *audit.Log) *desk.Loader {
	if w.cfg.Desk.DefinitionsDir == "" {
		return nil
	}
	e := w.deskEngine(d)
	// Who holds the lines awaiting approval follows the groups, in the same transaction.
	return &desk.Loader{Store: e.Store, Dir: w.cfg.Desk.DefinitionsDir, Audit: log, Log: d.Log, OnActivate: e.Activated}
}

// deskService is what the REST API serves the desk from: nil without a desk block, and
// its routes then answer 404.
// admin serves its administration, which the portal listener does not.
func (w *Wiring) deskService(d server.Deps, via string, admin deskapi.Admin) api.Desk {
	if w.cfg.Desk == nil {
		return nil
	}
	return deskapi.New(w.deskEngine(d), via, admin)
}

// deskAdmin is what the main listener administers the desk with.
func (w *Wiring) deskAdmin(d server.Deps, log *audit.Log) deskapi.Admin {
	if w.cfg.Desk == nil {
		return deskapi.Admin{}
	}
	m := w.deskMetricsOf(d)
	return deskapi.Admin{Loader: w.deskLoader(d, log), Reloaded: func(revision int, refused *desk.Refusal) {
		if refused != nil {
			m.refused.WithLabelValues(refused.Reason).Inc()
			return
		}
		m.revision.Set(float64(revision))
	}}
}

// runDesk activates the definitions of desk.definitions_dir once, at start (ADR 0074).
// There is no periodic reload. Refused definitions change nothing and do not stop the
// server; a failure to reach the database is tried again until there is an answer.
func (w *Wiring) runDesk(ctx context.Context, d server.Deps) error {
	c, err := w.shared(d)
	if err != nil {
		return err
	}
	m := w.deskMetricsOf(d)
	s := w.deskEngine(d).Store
	if w.cfg.Desk.DefinitionsDir == "" {
		d.Log.Warn("desk.definitions_dir is not set: the desk has no definitions of its own to activate")
		return nil
	}
	l := w.deskLoader(d, c.auditor.Log)
	for {
		_, err := l.Load(ctx, deskActor)
		var refused *desk.Refusal
		if errors.As(err, &refused) {
			m.refused.WithLabelValues(refused.Reason).Inc()
			d.Log.Error("desk definitions refused: the ones in force are unchanged", "reason", refused.Reason,
				"error", refused.Err.Error())
			err = nil
		}
		if err == nil {
			var active *desk.Definitions
			active, err = s.Active(ctx)
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			if err == nil {
				m.revision.Set(float64(active.Revision))
				return nil
			}
		}
		logFailure(d.Log, "desk definitions not loaded, will try again", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(deskRetry):
		}
	}
}
