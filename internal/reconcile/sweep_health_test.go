package reconcile_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// run describes one pass of a source that sees the disks named, with its
// health record.
func run(c *clock, source string, ok bool, serials ...string) *sdk.Batch {
	b := batch(c, source, sdk.ScopeFull)
	for _, s := range serials {
		b.Object(s, "device").Identify("serial", s)
	}
	b.Health = &sdk.Health{Target: source, OK: ok, Collector: "test"}
	if !ok {
		b.Health.Error = "connection refused"
	}
	return b
}

func sweep(t *testing.T, e *reconcile.Engine) []string {
	t.Helper()
	gone, err := e.SweepAbsent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return gone
}

// The sweep needs a source that looked again and did not find the object; a
// collection that stopped proves nothing (ADR 0007).
func TestAbsenceWaitsForTheSources(t *testing.T) {
	const (
		a = "arista:a"
		b = "arista:b"
	)
	type step struct {
		after   time.Duration
		source  string
		ok      bool
		serials []string
	}
	both := []step{{0, a, true, []string{"X"}}, {0, b, true, []string{"X"}}}
	for _, tc := range []struct {
		name  string
		steps []step
		idle  time.Duration // between the last step and the sweep
		gone  bool
	}{
		{"collector stopped", []step{{0, a, true, []string{"X"}}}, 24 * time.Hour, false},
		{"collector stopped past source_silent_after", []step{{0, a, true, []string{"X"}}}, 7*24*time.Hour + time.Second, true},
		{"failed passes do not count", []step{{0, a, true, []string{"X"}}, {time.Hour, a, false, nil}}, time.Hour, false},
		{"a successful pass misses it", []step{{0, a, true, []string{"X"}}, {time.Hour, a, true, nil}}, 0, true},
		{"a success within the heartbeat is no proof", []step{{0, a, true, []string{"X"}}, {10 * time.Minute, a, true, nil}}, time.Hour, false},
		{"one source of two looked again", append(slices.Clone(both), step{time.Hour, a, true, nil}), 0, false},
		{"all sources looked again", append(slices.Clone(both), step{time.Hour, a, true, nil}, step{0, b, true, nil}), 0, true},
		{"the other source is silent for good", append(slices.Clone(both), step{8 * 24 * time.Hour, a, true, nil}), 0, true},
		{"never succeeded", []step{{0, a, false, []string{"X"}}}, time.Hour, false},
		{"never succeeded past source_silent_after", []step{{0, a, false, []string{"X"}}}, 8 * 24 * time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute})
			var id string
			for _, s := range tc.steps {
				c.advance(s.after)
				r := apply(t, e, run(c, s.source, s.ok, s.serials...))
				if id == "" {
					id = r.Objects["X"]
				}
			}
			c.advance(tc.idle)
			// Past absent_after in every case, so only the sources decide.
			c.advance(31 * time.Minute)
			if gone := sweep(t, e); slices.Contains(gone, id) != tc.gone {
				t.Fatalf("swept %v, want gone=%v", gone, tc.gone)
			}
		})
	}
}

// A source that declares an object never sees it: its silence holds nothing.
func TestDeclaringSourceDoesNotHoldAnObject(t *testing.T) {
	e, _, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute})
	d := run(c, "catalog:a", true, "X")
	d.Confidence = sdk.Declared
	apply(t, e, d)
	id := apply(t, e, run(c, "arista:a", true, "X")).Objects["X"]
	c.advance(time.Hour)
	apply(t, e, run(c, "arista:a", true))
	if gone := sweep(t, e); !slices.Contains(gone, id) {
		t.Fatalf("swept %v, want %s", gone, id)
	}
}

func TestSourceSilentAfterIsConfigurable(t *testing.T) {
	e, _, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute, SourceSilentAfter: time.Hour})
	apply(t, e, run(c, "arista:a", true, "X"))
	c.advance(59 * time.Minute)
	if gone := sweep(t, e); len(gone) != 0 {
		t.Fatalf("swept %v before the bound", gone)
	}
	c.advance(2 * time.Minute)
	if gone := sweep(t, e); len(gone) != 1 {
		t.Fatalf("swept %v after the bound, want one", gone)
	}
}

// A target collected every hour under a 30-minute absent_after used to flap:
// absent between two runs, back at the next one.
func TestIntervalLongerThanAbsentAfterDoesNotFlap(t *testing.T) {
	e, s, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute})
	ctx := context.Background()
	id := apply(t, e, run(c, "intune:a", true, "X", "Y")).Objects["X"]
	for i := 0; i < 3; i++ {
		for m := 0; m < 6; m++ {
			c.advance(10 * time.Minute)
			if gone := sweep(t, e); len(gone) != 0 {
				t.Fatalf("run %d, minute %d: swept %v", i, (m+1)*10, gone)
			}
		}
		apply(t, e, run(c, "intune:a", true, "X", "Y"))
	}
	if hist, _ := s.History(ctx, id, "_status", 0); len(hist) != 1 {
		t.Fatalf("status flapped: %+v", hist)
	}
	// Really gone: the next successful run misses it.
	c.advance(time.Hour)
	apply(t, e, run(c, "intune:a", true, "Y"))
	if gone := sweep(t, e); !slices.Equal(gone, []string{id}) {
		t.Fatalf("swept %v, want %s", gone, id)
	}
}
