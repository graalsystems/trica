package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/pkg/sdk"
)

// movedDisk declares a disk in a controller of a server, then moves it into the
// server itself: its history holds both parents.
func (e *env) movedDisk(move bool) (disk, controller, server string) {
	e.t.Helper()
	b := sdk.NewBatch("declaration:test", sdk.ScopePartial)
	b.Confidence = sdk.Declared
	b.Object("host", "device").Identify(sdk.IDKey, e.ids["srv"])
	b.Object("ctl", "module").Identify("name", "Slot 0").In("host").Set("kind", "storage_controller")
	b.Object("dsk", "disk").Identify("serial", "D-MOVE").In("ctl").Set("name", "Disk 1")
	e.apply(b)
	if move {
		e.clk.advance(time.Hour)
		m := sdk.NewBatch("declaration:test", sdk.ScopePartial)
		m.Confidence = sdk.Declared
		m.Object("host", "device").Identify(sdk.IDKey, e.ids["srv"])
		m.Object("dsk", "disk").Identify("serial", "D-MOVE").In("host")
		e.apply(m)
	}
	return e.ids["dsk"], e.ids["ctl"], e.ids["srv"]
}

// The history of a parent follows the caller's read rights, like the parent
// itself: the entry stays, the id of an unreadable object does not.
func TestParentHistoryLeavesOutUnreadableIDs(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	disk, ctl, srv := e.movedDisk(true)
	e.grant("t-no-module", "disk", "device")
	e.grant("t-disk", "disk")

	for _, path := range []string{
		"/api/v1/objects/" + disk + "/history",
		"/api/v1/objects/" + disk + "/history?key=_parent",
		"/api/v1/objects/" + disk + "/timeline",
		"/api/v1/changes?from=2026-01-01T00:00:00Z&object=" + disk,
		"/api/v1/changes?from=2026-01-01T00:00:00Z",
	} {
		t.Run(path, func(t *testing.T) {
			r := e.get(path, "t-no-module")
			wantNoID(t, r, ctl, "the controller")
			// The readable parent is still given, and the entry still listed.
			if body := string(r.Body); !strings.Contains(body, srv) || !strings.Contains(body, "_parent") {
				t.Errorf("the move to the readable server is gone: %s", body)
			}
		})
	}
	t.Run("provenance", func(t *testing.T) {
		r := e.get("/api/v1/objects/"+disk+"/provenance", "t-disk")
		wantNoID(t, r, srv, "the server")
		if !strings.Contains(string(r.Body), "_parent") {
			t.Errorf("the provenance of the parent is gone: %s", r.Body)
		}
	})
	t.Run("a reader of everything", func(t *testing.T) {
		if body := string(e.get("/api/v1/objects/"+disk+"/history?key=_parent", tokReader).Body); !strings.Contains(body, ctl) || !strings.Contains(body, srv) {
			t.Errorf("history: %s", body)
		}
	})
}

// previewChanges previews a batch and returns the changes with the raw answer.
func (e *env) previewChanges(token string, b *sdk.Batch) ([]reconcile.PlannedChange, resp) {
	e.t.Helper()
	r := e.do("POST", "/api/v1/batches/preview", token, batchJSON(e.t, b))
	wantStatus(e.t, r, 200)
	var out api.PreviewOutcome
	if err := json.Unmarshal(r.Body, &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Result.Changes, r
}

func change(t *testing.T, changes []reconcile.PlannedChange, op string) reconcile.PlannedChange {
	t.Helper()
	for _, c := range changes {
		if c.Op == op {
			return c
		}
	}
	t.Fatalf("no %s change in %+v", op, changes)
	return reconcile.PlannedChange{}
}

// A preview names the objects a change involves only when the caller may read
// them: the former parent of a moved object, the other end of a relation.
func TestPreviewLeavesOutUnreadableIDs(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	_, ctl, srv := e.movedDisk(false)
	grantPropose := func(token string, types ...string) {
		e.auth.Tokens[token] = api.Grant{Principal: api.Principal{Subject: token, Kind: api.KindUser},
			Actions: []string{api.ActionRead, api.ActionPropose}, Types: types}
	}
	grantPropose("t-move", "disk", "device")

	t.Run("a move", func(t *testing.T) {
		changes, r := e.previewChanges("t-move", userBatch("", func(b *sdk.Batch) {
			b.Object("host", "device").Identify(sdk.IDKey, srv)
			b.Object("dsk", "disk").Identify("serial", "D-MOVE").In("host")
		}))
		wantNoID(t, r, ctl, "the controller")
		if c := change(t, changes, "move"); c.Before != nil || c.After != srv || c.Type != "disk" {
			t.Errorf("move: %+v", c)
		}
	})
	t.Run("a move into an object the batch creates", func(t *testing.T) {
		changes, _ := e.previewChanges("t-move", userBatch("", func(b *sdk.Batch) {
			b.Object("host", "device").Identify("serial", "NEW-SN").Identify("name", "new-host")
			b.Object("dsk", "disk").Identify("serial", "D-MOVE").In("host")
		}))
		if c := change(t, changes, "move"); c.After == nil {
			t.Errorf("the readable new parent is left out: %+v", c)
		}
	})
	t.Run("a relation that closes", func(t *testing.T) {
		// The server attributes a batch to its caller: one place per source, so
		// the first one is declared as the same source for the next to close it.
		b := sdk.NewBatch("user:t-place", sdk.ScopePartial)
		b.Confidence = sdk.Declared
		b.Object("room", "room").Identify("name", "room-1").In("site")
		b.Object("site", "site").Identify("code", "PAR1")
		b.Object("ap", "device").Identify("name", "ap-01")
		relate(b, "located_in", sdk.Ref("ap"), sdk.ByID("site", e.ids["paris"]))
		e.apply(b)
		grantPropose("t-place", "device", "room")
		e.clk.advance(time.Hour)
		move := sdk.NewBatch("user:t-place", sdk.ScopePartial)
		move.Confidence = sdk.Declared
		move.Object("ap", "device").Identify(sdk.IDKey, e.ids["ap"])
		relate(move, "located_in", sdk.Ref("ap"), sdk.ByID("room", e.ids["room"]))
		changes, r := e.previewChanges("t-place", move)
		wantNoID(t, r, e.ids["paris"], "the site")
		if c := change(t, changes, "unrelate"); c.OtherID != "" || c.Type != "device" {
			t.Errorf("unrelate: %+v", c)
		}
		if c := change(t, changes, "relate"); c.OtherID != e.ids["room"] {
			t.Errorf("relate: %+v", c)
		}
	})
}
