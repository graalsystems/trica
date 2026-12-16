package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/reconcile"
)

// rowVersions returns the xmin of the object, of its claims and of its relation
// claims: it changes exactly when a row is rewritten, which is what costs WAL.
func rowVersions(t *testing.T, e *reconcile.Engine, id string) (obj, claims string) {
	t.Helper()
	ctx := context.Background()
	if err := e.Store.Pool.QueryRow(ctx, `SELECT xmin::text FROM objects WHERE id = $1`, id).Scan(&obj); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Pool.QueryRow(ctx, `SELECT coalesce(string_agg(xmin::text, ',' ORDER BY key), '') FROM claims WHERE object_id = $1`, id).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	return
}

// An unchanged run inside the heartbeat window rewrites nothing; once the
// window is over it confirms the object and its claims. Without the guard every
// run rewrote every row (and the three GIN indexes of objects): ~20 MB of WAL a
// minute on a 2 GB database.
func TestUnchangedRunInsideHeartbeatWritesNothing(t *testing.T) {
	e, s, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute}) // heartbeat 10 min
	ctx := context.Background()
	r := apply(t, e, switchBatch(c, "sw-a1", "192.0.2.10"))
	id := r.Objects["sw"]
	o0, c0 := rowVersions(t, e, id)
	seen0 := c.t

	c.advance(5 * time.Minute)
	apply(t, e, switchBatch(c, "sw-a1", "192.0.2.10"))
	o1, c1 := rowVersions(t, e, id)
	if o1 != o0 || c1 != c0 {
		t.Fatalf("a run inside the heartbeat rewrote rows: object %s -> %s, claims %s -> %s", o0, o1, c0, c1)
	}
	if sw, _ := s.Object(ctx, id); !sw.LastSeen.Equal(seen0) {
		t.Fatalf("last_seen moved to %v inside the window, want %v", sw.LastSeen, seen0)
	}

	c.advance(5 * time.Minute) // 10 min since the last confirmation
	apply(t, e, switchBatch(c, "sw-a1", "192.0.2.10"))
	o2, c2 := rowVersions(t, e, id)
	if o2 == o1 || c2 == c1 {
		t.Fatalf("the heartbeat did not confirm the object after the window: %s / %s", o2, c2)
	}
	if sw, _ := s.Object(ctx, id); !sw.LastSeen.Equal(c.t) {
		t.Fatalf("last_seen %v, want %v", sw.LastSeen, c.t)
	}
}

// A coarse ConfirmEvery cannot outlast the absence cutoff: an object seen every
// run must never be swept.
func TestHeartbeatNeverLetsLiveObjectGoAbsent(t *testing.T) {
	e, s, c := newEngine(t, reconcile.Policy{AbsentAfter: 30 * time.Minute, ConfirmEvery: 24 * time.Hour})
	ctx := context.Background()
	r := apply(t, e, switchBatch(c, "sw-a1", "192.0.2.10"))
	for i := 0; i < 12; i++ { // 1 hour of 5-minute runs
		c.advance(5 * time.Minute)
		apply(t, e, switchBatch(c, "sw-a1", "192.0.2.10"))
		if _, err := e.SweepAbsent(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if sw, _ := s.Object(ctx, r.Objects["sw"]); sw.Status != "active" {
		t.Fatalf("a live object went %s", sw.Status)
	}
}
