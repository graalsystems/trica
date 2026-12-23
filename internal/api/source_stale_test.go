package api_test

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// declares applies the health record of a source that says how often it runs.
func (e *env) declares(source string, ok bool, interval, timeout time.Duration) {
	e.t.Helper()
	b := sdk.NewBatch(source, sdk.ScopePartial)
	b.Health = &sdk.Health{Target: "x", OK: ok, Collector: strings.SplitN(source, ":", 2)[0], Interval: interval, Timeout: timeout}
	e.apply(b)
}

type healthBody struct {
	Items []struct {
		Source            string `json:"source"`
		IntervalSeconds   int64  `json:"interval_seconds"`
		StaleAfterSeconds int64  `json:"stale_after_seconds"`
		Stale             bool   `json:"stale"`
	} `json:"items"`
}

func (e *env) stale() map[string]bool {
	e.t.Helper()
	r := e.get("/api/v1/health/collection?limit=100", tokReader)
	wantStatus(e.t, r, 200)
	var b healthBody
	r.json(e.t, &b)
	out := map[string]bool{}
	for _, h := range b.Items {
		out[h.Source] = h.Stale
	}
	return out
}

func TestReportedInstanceGoesStale(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.declares("acme:short", true, time.Minute, 10*time.Second)  // below the floor
	e.declares("acme:hourly", true, time.Hour, 30*time.Second)   // 3 h 30 s
	e.declares("acme:broken", false, 5*time.Minute, time.Minute) // 16 min
	e.declares("acme:silent-kind", true, 0, 0)                   // declares nothing
	e.declares("acme:sw-2", true, 24*time.Hour, 0)               // of the targets file: the file wins (1m, 10s)

	status := func(name string) string {
		t.Helper()
		return e.instance("/api/v1/collectors/acme/instances/"+name, tokReader).Status
	}
	want := func(when string, statuses map[string]string) {
		t.Helper()
		for name, s := range statuses {
			if got := status(name); got != s {
				t.Errorf("%s: %s is %s, want %s", when, name, got, s)
			}
		}
	}

	e.clk.advance(14 * time.Minute)
	// The server's own target keeps its rule, without the floor.
	want("14 min", map[string]string{"short": "ok", "hourly": "ok", "broken": "failing", "silent-kind": "ok", "sw-2": "stale"})
	e.clk.advance(3 * time.Minute)
	want("17 min", map[string]string{"short": "stale", "hourly": "ok", "broken": "stale", "silent-kind": "ok"})
	e.clk.advance(4 * time.Hour)
	want("4 h", map[string]string{"hourly": "stale", "silent-kind": "ok"})

	// The counts and the health board say the same.
	r := e.get("/api/v1/collectors/acme", tokReader)
	wantStatus(t, r, 200)
	var m struct {
		Counts struct{ Stale, OK int } `json:"counts"`
	}
	r.json(t, &m)
	if m.Counts.Stale != 4 || m.Counts.OK != 1 {
		t.Errorf("counts: %+v", m.Counts)
	}
	st := e.stale()
	if !st["acme:short"] || !st["acme:hourly"] || st["acme:silent-kind"] {
		t.Errorf("health board: %v", st)
	}

	// It runs again: no longer stale.
	e.declares("acme:short", true, time.Minute, 10*time.Second)
	want("after a run", map[string]string{"short": "ok"})
}

// A retired source leaves no series behind, so its alert clears.
func TestRetiredSourceHasNoMetrics(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.declares("acme:gone", true, time.Minute, 0)
	e.declares("acme:kept", true, time.Minute, 0)
	e.clk.advance(time.Hour)
	engine := &reconcile.Engine{Store: e.st, Now: e.clk.now}
	if _, err := engine.RetireSource(t.Context(), reconcile.Retirement{
		Source: "acme:gone", Actor: "cli", Window: func(_, _ time.Duration) time.Duration { return time.Minute },
	}); err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(e.srv.SourceMetrics())
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			got[f.GetName()+" "+m.GetLabel()[0].GetValue()] = true
		}
	}
	for _, name := range []string{"trica_source_last_attempt_age_seconds", "trica_source_stale_after_seconds"} {
		if got[name+" acme:gone"] || !got[name+" acme:kept"] {
			t.Errorf("%s: %v", name, got)
		}
	}
	st := e.stale()
	if _, ok := st["acme:gone"]; ok || !st["acme:kept"] {
		t.Errorf("health board: %v", st)
	}
}

func TestSourceMetrics(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.declares("acme:remote", true, 10*time.Minute, time.Minute)
	e.declares("acme:plain", true, 0, 0)
	e.clk.advance(time.Hour)
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(e.srv.SourceMetrics())
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			got[f.GetName()+" "+m.GetLabel()[0].GetValue()] = m.GetGauge().GetValue()
		}
	}
	for series, v := range map[string]float64{
		"trica_source_last_attempt_age_seconds acme:remote": 3600,
		"trica_source_last_attempt_age_seconds acme:plain":  3600,
		"trica_source_stale_after_seconds acme:remote":      31 * 60,
	} {
		if got[series] != v {
			t.Errorf("%s = %v, want %v", series, got[series], v)
		}
	}
	if _, ok := got["trica_source_stale_after_seconds acme:plain"]; ok {
		names := make([]string, 0, len(got))
		for k := range got {
			names = append(names, k)
		}
		sort.Strings(names)
		t.Errorf("a source that declares nothing has a threshold: %v", names)
	}
}
