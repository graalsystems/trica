package wiring

import (
	"slices"
	"testing"

	"github.com/graalsystems/trica/internal/live"
	"github.com/graalsystems/trica/internal/server"
)

// The portal role starts the portal and its theme, whatever else the configuration asks
// for: validation refuses such a configuration, and this is the second barrier (ADR 0080).
func TestPortalRoleComponents(t *testing.T) {
	cfg := &server.Config{
		Role:      server.RolePortal,
		HTTP:      server.HTTPConfig{Addr: ":8080", PortalAddr: ":8082"},
		Transport: server.TransportConfig{Addr: ":8443", CADir: "/x", Hosts: []string{"a"}},
		Collect:   server.CollectConfig{TargetsFile: "/x"},
		Live:      &live.Config{},
	}
	names := func() (out []string) {
		for _, c := range New(cfg, "test").Components() {
			// Nothing is mounted on the listener of the probes.
			if c.Mount != nil {
				t.Errorf("component %s mounts routes on http.addr", c.Name)
			}
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"portal", "theme"}) {
		t.Errorf("components = %v", got)
	}
	cfg.Web.Disabled = true
	if got := names(); !slices.Equal(got, []string{"portal"}) {
		t.Errorf("components without the web UI = %v", got)
	}
}
