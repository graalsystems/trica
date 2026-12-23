package server

import (
	"strings"
	"testing"
)

// portalRoleYAML is the smallest configuration of the portal role.
const portalRoleYAML = "role: portal\nhttp: {portal_addr: \":8082\"}\nauth: {oidc: {issuer: \"https://id.example.org\", audience: [a]}}\n"

func TestPortalRoleConfig(t *testing.T) {
	for _, env := range []string{"TRICA_HTTP_ADDR", "TRICA_LOG_LEVEL", "TRICA_OIDC_ISSUER", "TRICA_TRANSPORT_ADDR"} {
		t.Setenv(env, "")
	}
	load := func(body string) (*Config, error) { return LoadConfig(writeFile(t, "c.yaml", body)) }

	c, err := load("log_level: info\n")
	if err != nil || c.Role != RoleFull || c.PortalRole() || !*c.MigrateOnStart {
		t.Fatalf("the default role: %+v %v", c, err)
	}
	c, err = load(portalRoleYAML)
	if err != nil || !c.PortalRole() || *c.MigrateOnStart {
		t.Fatalf("the portal role: %+v %v", c, err)
	}
	if _, err := load(portalRoleYAML + "migrate_on_start: false\nmcp: {disabled: false}\ndeduce: {disabled: false}\n"); err != nil {
		t.Fatalf("keys without a secret are not refused: %v", err)
	}

	for name, c := range map[string]struct{ body, want string }{
		"unknown role":      {"role: porta\n", "role \"porta\""},
		"no portal address": {"role: portal\n", "portal_addr"},
		"no OIDC":           {"role: portal\nhttp: {portal_addr: \":8082\"}\n", "auth.oidc"},
		"transport":         {portalRoleYAML + "transport: {addr: \":8443\", ca_dir: /x, hosts: [a]}\n", "transport"},
		"a CA alone":        {portalRoleYAML + "transport: {ca_dir: /x}\n", "transport"},
		"collection":        {portalRoleYAML + "collect: {targets_file: /x}\n", "collect"},
		"live":              {portalRoleYAML + "live: {url: \"https://m.example.org\", sources: [{kind: node}]}\n", "live"},
		"migrations":        {portalRoleYAML + "migrate_on_start: true\n", "migrate_on_start"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(c.body); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want one naming %q", err, c.want)
			}
		})
	}

	t.Run("transport from the environment", func(t *testing.T) {
		t.Setenv("TRICA_TRANSPORT_ADDR", ":8443")
		if _, err := load(portalRoleYAML); err == nil {
			t.Fatal("accepted")
		}
	})
}
