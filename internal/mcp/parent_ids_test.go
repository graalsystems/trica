package mcp_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
)

// The tools give a readable object, but not the id of a parent or a site the
// caller cannot read.
func TestToolsLeaveOutUnreadableParentAndSiteIDs(t *testing.T) {
	e := newEnv(t, proposeMCP, false)
	e.disk(e.clk.now(), "srv-01", "D-GROW", "ssd", reading{days(40), 10, 0}, reading{0, 50, 0})
	e.disk(e.clk.now(), "srv-02", "D-WORN", "ssd", reading{0, 90, 0})
	e.disk(e.clk.now(), "srv-03", "D-NEW", "ssd", reading{0, 1, 0})
	e.auth.Tokens["t-parts"] = api.Grant{Principal: api.Principal{Subject: "parts-reader", Kind: api.KindUser}, Actions: []string{api.ActionRead}, Types: []string{"interface", "disk"}}
	cs := e.connect(e.as("t-parts"))
	port := e.ids["sw-a1/Ethernet1"]
	hidden := []string{e.ids["sw-a1"], e.ids["paris"], e.ids["srv-01"], e.ids["srv-02"], e.ids["srv-03"]}

	for _, c := range []struct {
		tool string
		args m
	}{
		{"get_object", m{"object": port}},
		{"get_object", m{"object": port, "at": "0m"}},
		{"object_summary", m{"object": port}},
		{"search", m{"query": "type:interface name:Ethernet1"}},
		{"list_objects", m{"type": "interface", "limit": 100}},
		{"filter_objects", m{"type": "interface", "limit": 100, "filters": []m{{"attribute": "oper_status", "op": "eq", "value": "up"}}}},
		{"forecast_threshold", m{"type": "disk", "attribute": "wear_pct", "threshold": 80, "horizon_days": 365}},
	} {
		t.Run(c.tool+fmt.Sprint(len(c.args)), func(t *testing.T) {
			a := ok(t, cs, c.tool, c.args)
			// Provenance, the timeline and the relations are covered apart.
			data := a.Data
			if c.tool == "object_summary" {
				data = m{"object": a.Data["object"]}
			}
			got := fmt.Sprint(data)
			for _, id := range hidden {
				if strings.Contains(got, id) {
					t.Errorf("the id %s of an object the caller cannot read is returned: %s", id, got)
				}
			}
		})
	}
	// Each of the three lists of the forecast is filled, so each was checked.
	a := ok(t, cs, "forecast_threshold", m{"type": "disk", "attribute": "wear_pct", "threshold": 80, "horizon_days": 365})
	for _, list := range []string{"items", "already_crossed", "insufficient_history"} {
		if l, _ := a.Data[list].([]any); len(l) == 0 {
			t.Errorf("%s is empty: %v", list, a.Data)
		}
	}
	// A reader of everything still gets them.
	full := e.connect(e.as(tokReader))
	if got := str(t, ok(t, full, "get_object", m{"object": port}).Data, "parent_id"); got != e.ids["sw-a1"] {
		t.Errorf("parent_id of the port for a reader of everything: %q", got)
	}
}
