package api_test

import (
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/reconcile"
)

// grant adds a reader limited to these object types. The authorizer finds a
// grant by its subject: each token has its own.
func (e *env) grant(token string, types ...string) {
	e.auth.Tokens[token] = api.Grant{Principal: api.Principal{Subject: token, Kind: api.KindUser}, Actions: []string{api.ActionRead}, Types: types}
}

// wantNoID fails when the answer names the object id anywhere.
func wantNoID(t *testing.T, r resp, id, what string) {
	t.Helper()
	wantStatus(t, r, 200)
	if strings.Contains(string(r.Body), id) {
		t.Errorf("the id of %s, which the caller cannot read, is returned: %s", what, r.Body)
	}
}

// An object the caller reads stays readable, but the id of a parent or a site
// the caller cannot read is left out, wherever the object is shown.
func TestUnreadableParentAndSiteIDsAreLeftOut(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	e.grant("t-ports", "interface")
	sw, paris, e1 := e.ids["sw"], e.ids["paris"], e.ids["e1"]

	for _, path := range []string{
		"/api/v1/objects/" + e1,
		"/api/v1/objects/" + e1 + "?at=" + e.clk.now().UTC().Format("2006-01-02T15:04:05Z"),
		"/api/v1/objects?type=interface",
		"/api/v1/search?q=type:interface",
	} {
		t.Run(path, func(t *testing.T) {
			r := e.get(path, "t-ports")
			wantNoID(t, r, sw, "the switch")
			wantNoID(t, r, paris, "the site")
			if !strings.Contains(string(r.Body), e1) {
				t.Errorf("the readable port is no longer listed: %s", r.Body)
			}
		})
	}
	t.Run("relations in bulk", func(t *testing.T) {
		// The rack-and-device reader reads both ends of mounted_in, not the site.
		r := e.get("/api/v1/relations?type=mounted_in", tokRackView)
		wantNoID(t, r, paris, "the site")
		wantNoID(t, r, e.ids["lyon"], "the other site")
		if !strings.Contains(string(r.Body), e.ids["rack-p"]) {
			t.Errorf("the readable rack is no longer listed: %s", r.Body)
		}
	})
	t.Run("a readable parent and site are still given", func(t *testing.T) {
		e.grant("t-all-three", "interface", "device", "site")
		for _, tok := range []string{"t-all-three", tokReader} {
			got := e.get("/api/v1/objects/"+e1, tok).obj(t)
			if got["parent_id"] != sw || got["site_id"] != paris {
				t.Errorf("%s: parent_id %v, site_id %v", tok, got["parent_id"], got["site_id"])
			}
		}
	})
}

// A part drawn on a face does not name a controller the caller cannot read.
func TestObjectFacesLeaveOutAnUnreadableParent(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	id := e.srvWithParts()
	e.grant("t-no-module", "device", "disk", "device_type", "rack")
	r := e.get("/api/v1/objects/"+id+"/faces", "t-no-module")
	wantNoID(t, r, e.ids["ctl"], "the controller")
	if !strings.Contains(string(r.Body), e.ids["d1"]) {
		t.Errorf("the readable disk is no longer listed: %s", r.Body)
	}
}
