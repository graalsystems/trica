package mcp_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/pkg/sdk"
)

// movedDisk declares a disk in a controller of srv-01, then, when move is set,
// moves it into the server itself.
func (e *env) movedDisk(move bool) (disk, controller, server string) {
	e.t.Helper()
	b := sdk.NewBatch("declaration:test", sdk.ScopePartial)
	b.Confidence = sdk.Declared
	b.Object("host", "device").Identify(sdk.IDKey, e.ids["srv-01"])
	b.Object("ctl", "module").Identify("name", "Slot 0").In("host").Set("kind", "storage_controller")
	b.Object("dsk", "disk").Identify("serial", "D-MOVE").In("ctl").Set("name", "Disk 1")
	e.apply(b)
	if move {
		e.clk.advance(time.Hour)
		m := sdk.NewBatch("declaration:test", sdk.ScopePartial)
		m.Confidence = sdk.Declared
		m.Object("host", "device").Identify(sdk.IDKey, e.ids["srv-01"])
		m.Object("dsk", "disk").Identify("serial", "D-MOVE").In("host")
		e.apply(m)
	}
	return e.ids["dsk"], e.ids["ctl"], e.ids["srv-01"]
}

func TestToolsLeaveOutUnreadableParentHistory(t *testing.T) {
	e := newEnv(t, proposeMCP, false)
	disk, ctl, srv := e.movedDisk(true)
	e.auth.Tokens["t-no-module"] = api.Grant{Principal: api.Principal{Subject: "no-module", Kind: api.KindUser}, Actions: []string{api.ActionRead}, Types: []string{"disk", "device"}}
	cs := e.connect(e.as("t-no-module"))
	for _, c := range []struct {
		tool string
		args m
	}{
		{"object_history", m{"object": disk}},
		{"object_history", m{"object": disk, "attribute": "_parent"}},
		{"changes_since", m{"since": "2026-01-01", "object": disk, "only": "changes", "limit": 100}},
		{"changes_since", m{"since": "2026-01-01", "only": "changes", "limit": 1000}},
		{"object_summary", m{"object": disk}},
	} {
		t.Run(c.tool+fmt.Sprint(len(c.args)), func(t *testing.T) {
			got := fmt.Sprint(ok(t, cs, c.tool, c.args).Data)
			if strings.Contains(got, ctl) {
				t.Errorf("the controller, which the caller cannot read, is named: %s", got)
			}
			if !strings.Contains(got, srv) {
				t.Errorf("the readable server is gone: %s", got)
			}
		})
	}
}

func TestProposeChangePreviewLeavesOutUnreadableIDs(t *testing.T) {
	e := newEnv(t, proposeMCP, false)
	_, ctl, srv := e.movedDisk(false)
	e.auth.Tokens["t-move"] = api.Grant{Principal: api.Principal{Subject: "mover", Kind: api.KindUser},
		Actions: []string{api.ActionRead, api.ActionPropose}, Types: []string{"disk", "device"}}
	a := ok(t, e.connect(e.as("t-move")), "propose_change", m{"reason": "the disk sits in the server", "objects": []m{
		{"ref": "host", "type": "device", "identity": m{sdk.IDKey: srv}},
		{"ref": "dsk", "type": "disk", "identity": m{"serial": "D-MOVE"}, "parent": "host"},
	}})
	got := fmt.Sprint(a.Data)
	if strings.Contains(got, ctl) {
		t.Errorf("the controller, which the caller cannot read, is named: %s", got)
	}
	if !strings.Contains(got, "move") || !strings.Contains(got, srv) {
		t.Errorf("the move is gone: %s", got)
	}
}
