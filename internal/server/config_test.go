package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	c, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTP.Addr != ":8080" || c.HTTP.ShutdownTimeout != 20*time.Second || c.SweepInterval != time.Minute ||
		!*c.MigrateOnStart || c.LogLevel != "info" {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestLoadConfigFileAndEnvironment(t *testing.T) {
	p := writeFile(t, "trica.yaml", `
http: {addr: ":9000", shutdown_timeout: 5s}
sweep_interval: 2m
migrate_on_start: false
log_level: debug
policy:
  absent_after: 1h
  propose: ["mcp:*"]
`)
	t.Setenv("TRICA_HTTP_ADDR", "127.0.0.1:7000")
	t.Setenv("TRICA_LOG_LEVEL", "")
	c, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTP.Addr != "127.0.0.1:7000" {
		t.Errorf("environment did not override the file: %q", c.HTTP.Addr)
	}
	if c.HTTP.ShutdownTimeout != 5*time.Second || c.SweepInterval != 2*time.Minute || *c.MigrateOnStart || c.LogLevel != "debug" {
		t.Errorf("file not applied: %+v", c)
	}
	if c.Policy.AbsentAfter != time.Hour || len(c.Policy.Propose) != 1 {
		t.Errorf("policy not applied: %+v", c.Policy)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	for name, body := range map[string]string{
		"unknown field":            "htp: {addr: x}\n",
		"bad level":                "log_level: loud\n",
		"bad duration":             "sweep_interval: often\n",
		"unknown collect key":      "collect: {targets: x}\n",
		"portal without OIDC":      "http: {portal_addr: \":8082\"}\n",
		"empty interactive client": "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [\"\"]}}\n",

		"ID token bearer with interactive clients": "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [web]}}\nweb: {oidc: {client_id: web, bearer: id_token}}\n",
		"human only without interactive clients":   "auth: {human_only_decisions: true, oidc: {issuer: \"https://id.example.org\", audience: [a]}}\n",
		"human only without oidc":                  "auth: {human_only_decisions: true}\n",

		"MCP audiences without OIDC": "mcp: {audiences: [m]}\n",
		"empty MCP audience":         "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a]}}\nmcp: {audiences: [\"\"]}\n",
		"MCP audience of the API":    "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a]}}\nmcp: {audiences: [a]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadConfig(writeFile(t, "c.yaml", body)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestCollectTargetsFile(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	c, err := LoadConfig(writeFile(t, "c.yaml", "collect: {targets_file: /etc/trica/collect/targets.yaml}\n"))
	if err != nil || c.Collect.TargetsFile != "/etc/trica/collect/targets.yaml" {
		t.Fatalf("%+v %v", c.Collect, err)
	}
	if c, err = LoadConfig(writeFile(t, "d.yaml", "log_level: info\n")); err != nil || c.Collect.TargetsFile != "" {
		t.Fatalf("collecting must be off by default: %+v %v", c.Collect, err)
	}
}

// The operator's device-type directory: from the file or the environment,
// and a start refused when it is not a directory, rather than a library
// that silently lacks the operator's models.
func TestDeviceTypesExtraDir(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	t.Setenv("TRICA_DEVICETYPES_EXTRA_DIR", "")
	dir := t.TempDir()
	c, err := LoadConfig(writeFile(t, "c.yaml", "devicetypes: {extra_dir: "+dir+"}\n"))
	if err != nil || c.DeviceTypes.ExtraDir != dir {
		t.Fatalf("%+v %v", c.DeviceTypes, err)
	}
	other := t.TempDir()
	t.Setenv("TRICA_DEVICETYPES_EXTRA_DIR", other)
	if c, err = LoadConfig(""); err != nil || c.DeviceTypes.ExtraDir != other {
		t.Fatalf("environment: %+v %v", c.DeviceTypes, err)
	}
	t.Setenv("TRICA_DEVICETYPES_EXTRA_DIR", "")
	for _, bad := range []string{filepath.Join(dir, "missing"), writeFile(t, "file", "x")} {
		if _, err := LoadConfig(writeFile(t, "d.yaml", "devicetypes: {extra_dir: "+bad+"}\n")); err == nil || !strings.Contains(err.Error(), "extra_dir") {
			t.Errorf("%s: %v, want a refusal", bad, err)
		}
	}
}

func TestDatabaseURL(t *testing.T) {
	t.Setenv(EnvDatabaseURL, "")
	c := &Config{}
	if _, err := c.DatabaseURL(); err == nil {
		t.Fatal("no source accepted")
	}
	c.Database.URLFile = writeFile(t, "url", "  postgres://from-file\n")
	if u, err := c.DatabaseURL(); err != nil || u != "postgres://from-file" {
		t.Fatalf("file: %q %v", u, err)
	}
	t.Setenv(EnvDatabaseURL, "postgres://from-env")
	if u, _ := c.DatabaseURL(); u != "postgres://from-env" {
		t.Fatalf("environment does not take precedence: %q", u)
	}
	t.Setenv(EnvDatabaseURL, "")
	c.Database.URLFile = writeFile(t, "empty", "\n")
	if _, err := c.DatabaseURL(); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty file: %v", err)
	}
	c.Database.URLFile = filepath.Join(t.TempDir(), "absent")
	if _, err := c.DatabaseURL(); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestLiveBlock(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	c, err := LoadConfig("")
	if err != nil || c.Live != nil {
		t.Fatalf("without a live block the overlay is off: %v %+v", err, c.Live)
	}
	p := writeFile(t, "trica.yaml", `
live:
  url: https://metrics.example.net/prometheus
  username: trica
  password: file:/run/secrets/live/password
  refresh: 1m
  tls: {ca_file: /etc/trica/ca.pem}
  sources:
    - kind: arista
      matchers: {job: arista-exporter}
    - kind: generic
      name: snmp
      metrics: {rx: ifHCInOctets, tx: ifHCOutOctets, oper: "-"}
      labels: {device: [instance], interface: ifName}
`)
	c, err = LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Live == nil || c.Live.Refresh != time.Minute || c.Live.Timeout != 5*time.Second || len(c.Live.Sources) != 2 {
		t.Fatalf("live block: %+v", c.Live)
	}
	bad := writeFile(t, "bad.yaml", "live:\n  url: https://metrics.example.net\n  password: hunter2\n  sources: [{kind: node}]\n")
	if _, err := LoadConfig(bad); err == nil || !strings.Contains(err.Error(), "live.password") {
		t.Fatalf("a password value stops the start: %v", err)
	}
	typo := writeFile(t, "typo.yaml", "live:\n  url: https://metrics.example.net\n  sources: [{kind: node, metric: {rx: x}}]\n")
	if _, err := LoadConfig(typo); err == nil {
		t.Fatal("an unknown key in the live block stops the start")
	}
}

func TestWebThemeConfig(t *testing.T) {
	dir := t.TempDir()
	sum := strings.Repeat("ab", 32)
	good := map[string]string{
		"builtin": "web: {theme: {builtin: flat}}",
		"path":    "web: {theme: {path: " + dir + ", reload: 30s}}",
		"url":     "web: {theme: {url: https://assets.example.net/t.zip, sha256: " + sum + "}}",
		"locked":  "web: {theme: {builtin: flat, locked: true}}",
	}
	for name, yaml := range good {
		t.Run(name, func(t *testing.T) {
			c, err := LoadConfig(writeFile(t, "c.yaml", yaml))
			if err != nil {
				t.Fatal(err)
			}
			if c.Web.Theme == nil || c.Web.Theme.Reload == 0 {
				t.Fatalf("theme: %+v", c.Web.Theme)
			}
		})
	}
	if c, _ := LoadConfig(writeFile(t, "c.yaml", "web: {theme: {path: "+dir+"}}")); c.Web.Theme.Reload != time.Minute {
		t.Errorf("reload defaults to %v, want 1m", c.Web.Theme.Reload)
	}
	bad := map[string]struct{ yaml, want string }{
		"two sources":      {"web: {theme: {builtin: flat, path: " + dir + "}}", "one of builtin, path and url"},
		"no source":        {"web: {theme: {}}", "needs builtin, path or url"},
		"locked alone":     {"web: {theme: {locked: true}}", "needs builtin, path or url"},
		"unknown built-in": {"web: {theme: {builtin: neon}}", "not a built-in theme"},
		"missing path":     {"web: {theme: {path: " + dir + "/none}}", "web.theme.path"},
		"negative reload":  {"web: {theme: {path: " + dir + ", reload: -1s}}", "negative"},
		"unknown key":      {"web: {theme: {builtin: flat, colour: red}}", "colour"},
		"url without sha":  {"web: {theme: {url: https://x.example.net/t.zip}}", "sha256"},
		"bad sha":          {"web: {theme: {url: https://x.example.net/t.zip, sha256: ABC}}", "sha256"},
		"sha without url":  {"web: {theme: {builtin: flat, sha256: " + sum + "}}", "goes with"},
		"http url":         {"web: {theme: {url: http://x.example.net/t.zip, sha256: " + sum + "}}", "https"},
		"url credentials":  {"web: {theme: {url: https://u:p@x.example.net/t.zip, sha256: " + sum + "}}", "credentials"},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := LoadConfig(writeFile(t, "c.yaml", c.yaml))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestInteractiveClients(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	c, err := LoadConfig(writeFile(t, "c.yaml", "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [web]}}\nweb: {oidc: {client_id: web, bearer: access_token}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Auth.OIDC.InteractiveClients; len(got) != 1 || got[0] != "web" {
		t.Fatalf("interactive_clients = %v", got)
	}
}

func TestHumanOnlyDecisions(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	oidc := "oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [web]}"
	for body, want := range map[string]bool{"auth: {" + oidc + "}\n": false, "auth: {human_only_decisions: true, " + oidc + "}\n": true} {
		c, err := LoadConfig(writeFile(t, "c.yaml", body))
		if err != nil {
			t.Fatal(err)
		}
		if c.Auth.HumanOnlyDecisions != want {
			t.Errorf("%q: human_only_decisions = %v", body, c.Auth.HumanOnlyDecisions)
		}
	}
}

func TestDeskBlock(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	t.Setenv("TRICA_OIDC_ISSUER", "")
	const oidc = "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [web]}}\n"
	load := func(body string) (*Config, error) { return LoadConfig(writeFile(t, "c.yaml", body)) }

	c, err := load(oidc)
	if err != nil || c.Desk != nil {
		t.Fatalf("without a desk block: desk=%+v err=%v", c.Desk, err)
	}
	c, err = load(oidc + `desk:
  definitions_dir: /etc/trica/desk
  public_url: https://support.example.org
  console_url: https://trica.example.org
  webhooks: [{name: agents, url: "https://agents.example.org/hook", auth: bearer, secret: "file:/run/secrets/hook"}]
  secrets: [{name: provider, file: /run/secrets/provider}]
  notify: {smtp: {host: mail.example.org, from: desk@example.org}}
`)
	if err != nil {
		t.Fatal(err)
	}
	if d := c.Desk; d == nil || d.DefinitionsDir != "/etc/trica/desk" || d.PublicURL != "https://support.example.org" ||
		d.ConsoleURL != "https://trica.example.org" || len(d.Webhooks) != 1 || d.Secrets == nil || d.Notify == nil {
		t.Fatalf("desk = %+v", c.Desk)
	}
	for name, body := range map[string]string{
		"unknown key":               oidc + "desk: {definitions: /x}\n",
		"no OIDC":                   "desk: {}\n",
		"no interactive clients":    "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a]}}\ndesk: {}\n",
		"empty interactive clients": "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: []}}\ndesk: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(body); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

const inventoryOIDC = "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a], interactive_clients: [web]}}\nweb: {oidc: {client_id: web, bearer: access_token}}\n"

func TestPortalInventoryBlock(t *testing.T) {
	t.Setenv("TRICA_HTTP_ADDR", "")
	t.Setenv("TRICA_LOG_LEVEL", "")
	load := func(http string) (*Config, error) {
		return LoadConfig(writeFile(t, "c.yaml", inventoryOIDC+"http: {portal_addr: \":8082\""+http+"}\n"))
	}
	c, err := load("")
	if err != nil || c.HTTP.PortalInventory != nil {
		t.Fatalf("absent: %v, %+v", err, c.HTTP.PortalInventory)
	}
	c, err = load(", portal_inventory: {claim: acr, values: [mfa]}")
	if err != nil {
		t.Fatal(err)
	}
	p := c.HTTP.PortalInventory
	if p.MaxTokenLifetime != 15*time.Minute || p.MaxPage != 100 || p.MaxAge != 0 ||
		p.RateLimit.PerPerson != (RateLimitConfig{Rate: 1, Burst: 30}) || p.RateLimit.PerAddress != (RateLimitConfig{Rate: 3, Burst: 60}) {
		t.Errorf("defaults: %+v", p)
	}
	c, err = load(", portal_inventory: {claim: amr, values: [otp], max_age: 5m, max_token_lifetime: 1h, max_page: 20, rate_limit: {per_person: {rate: 2, burst: 5}}}")
	if err != nil {
		t.Fatal(err)
	}
	p = c.HTTP.PortalInventory
	if p.Claim != "amr" || p.MaxAge != 5*time.Minute || p.MaxTokenLifetime != time.Hour || p.MaxPage != 20 ||
		p.RateLimit.PerPerson != (RateLimitConfig{Rate: 2, Burst: 5}) || p.RateLimit.PerAddress.Burst != 60 {
		t.Errorf("explicit: %+v", p)
	}
	for key, body := range map[string]string{
		"claim":              ", portal_inventory: {values: [mfa]}",
		"claim unknown":      ", portal_inventory: {claim: groups, values: [mfa]}",
		"values":             ", portal_inventory: {claim: acr}",
		"values empty entry": ", portal_inventory: {claim: acr, values: [\"\"]}",
		"max_token_lifetime": ", portal_inventory: {claim: acr, values: [mfa], max_token_lifetime: 2h}",
		"max_age":            ", portal_inventory: {claim: acr, values: [mfa], max_age: -1m}",
		"max_page":           ", portal_inventory: {claim: acr, values: [mfa], max_page: -3}",
		"rate_limit":         ", portal_inventory: {claim: acr, values: [mfa], rate_limit: {per_person: {rate: -1}}}",
	} {
		if _, err := load(body); err == nil || !strings.Contains(err.Error(), "http.portal_inventory") {
			t.Errorf("%s: %v", key, err)
		}
	}
	for name, body := range map[string]string{
		"no portal_addr":         inventoryOIDC + "http: {portal_inventory: {claim: acr, values: [mfa]}}\n",
		"no interactive_clients": "auth: {oidc: {issuer: \"https://id.example.org\", audience: [a]}}\nhttp: {portal_addr: \":8082\", portal_inventory: {claim: acr, values: [mfa]}}\n",
	} {
		if _, err := LoadConfig(writeFile(t, "c.yaml", body)); err == nil || !strings.Contains(err.Error(), "http.portal_inventory") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
