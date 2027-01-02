package wiring

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/collect/runner"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/devicetypes"
	"github.com/graalsystems/trica/internal/graph"
	"github.com/graalsystems/trica/internal/mcp"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/server"
	"github.com/graalsystems/trica/internal/theme"
	"github.com/graalsystems/trica/internal/web"
)

// Wiring holds what the components of one server share: the authenticator and
// policy, the audit log, the rate limiter and the dependency graph. They are
// built from the store when the first component mounts (the store does not
// exist before the server starts), then shared.
type Wiring struct {
	cfg     *server.Config
	version string

	once    sync.Once
	core    *core
	coreErr error

	transportAddr atomic.Value // string, the bound address of the transport
	portalAddr    atomic.Value // string, the bound address of the portal
	deskOnce      sync.Once
	desk          *desk.Engine

	deskMetricsOnce sync.Once
	deskMetrics     *deskMetrics

	libOnce sync.Once
	lib     *devicetypes.Index // nil when the library did not load

	targetsOnce sync.Once
	targets     []collect.Target
	targetsErr  error
	themeOnce   sync.Once
	theme       *theme.Service // nil when no theme is configured
	themeErr    error
	// themeClient downloads a theme URL; nil means the default client.
	themeClient *http.Client
	// oidcClient fetches the issuer's documents; nil means the default client.
	oidcClient *http.Client
}

// core is the shared state.
type core struct {
	authz   *Authorizer
	auditor *Auditor
	limiter *auth.RateLimiter
	cache   *graph.Cache
	// invalidate chains the cache's invalidation onto the engine's OnCommit,
	// once, whichever of the API and the MCP server mounts first.
	invalidate sync.Once
	// refusals records what the API and the MCP server cannot: the 401, 403
	// and 429 answered before or around their handlers (#56). It is shared,
	// so that one caller's 429s are sampled once across both.
	refusals func(http.Handler) http.Handler
	// proxies finds the client behind the trusted reverse proxies, outermost on
	// the API and MCP so that the limiter and the audit see it.
	proxies func(http.Handler) http.Handler
}

// New returns the wiring for cfg.
func New(cfg *server.Config, version string) *Wiring {
	return &Wiring{cfg: cfg, version: version}
}

// TransportAddr is the address the transport listens on, once it does (empty
// when the transport is disabled or not started yet).
func (w *Wiring) TransportAddr() string {
	a, _ := w.transportAddr.Load().(string)
	return a
}

// PortalAddr is the address the portal listens on, once it does (empty when
// http.portal_addr is unset or the portal is not started yet).
func (w *Wiring) PortalAddr() string {
	a, _ := w.portalAddr.Load().(string)
	return a
}

// Components lists what a server mounts besides health and metrics. Mount
// order matters only in that the catch-all UI is registered on "/", which the
// mux ranks below every more specific pattern.
func (w *Wiring) Components() []server.Component {
	if w.cfg.PortalRole() {
		return w.portalComponents()
	}
	cs := []server.Component{
		{Name: "api", Mount: w.mountAPI, Run: w.runGraphRefresh},
	}
	if !w.cfg.MCP.Disabled {
		cs = append(cs, server.Component{Name: "mcp", Mount: w.mountMCP})
	}
	if !w.cfg.Web.Disabled {
		cs = append(cs, server.Component{Name: "web", Mount: w.mountWeb})
	}
	cs = append(cs, server.Component{Name: "theme", Run: w.runTheme})
	if !w.cfg.Deduce.Disabled {
		cs = append(cs, server.Component{Name: "deduce", Run: w.runDeduce})
	}
	if w.cfg.HTTP.PortalAddr != "" {
		cs = append(cs, server.Component{Name: "portal", Run: w.runPortal})
	}
	if w.cfg.Transport.Addr != "" {
		cs = append(cs, server.Component{Name: "transport", Run: w.runTransport})
	}
	if w.cfg.Desk != nil {
		cs = append(cs, server.Component{Name: "desk", Run: w.runDesk},
			server.Component{Name: "desk-worker", Run: w.runDeskWorker})
	}
	if w.cfg.Collect.TargetsFile != "" {
		cs = append(cs, server.Component{Name: "collect", Run: w.runCollect})
	}
	cs = append(cs, server.Component{Name: "devicetypes", Run: w.runDeviceTypes})
	cs = append(cs, server.Component{Name: "audit-anchor", Run: w.runAuditAnchor})
	return cs
}

// shared builds the shared state once.
func (w *Wiring) shared(d server.Deps) (*core, error) {
	w.once.Do(func() { w.core, w.coreErr = w.build(d) })
	return w.core, w.coreErr
}

func (w *Wiring) build(d server.Deps) (*core, error) {
	pol, err := w.policy()
	if err != nil {
		return nil, err
	}
	a := &auth.Authenticator{
		Tokens: &auth.TokenStore{Store: d.Store, Policy: pol},
		Policy: pol,
		Logger: d.Log,
	}
	if o := w.cfg.Auth.OIDC; o != nil {
		cfg := oidcConfig(o, pol)
		cfg.HTTPClient = w.oidcClient
		cfg.MCPAudience = w.cfg.MCP.Audiences
		a.OIDC, err = startOIDC(d.Log, cfg)
		if err != nil {
			return nil, err
		}
	}
	trusted, err := auth.ParseTrustedProxies(w.cfg.HTTP.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("http.trusted_proxies: %w", err)
	}
	rl := w.cfg.Auth.RateLimit
	al := &audit.Log{Store: d.Store}
	return &core{
		authz:   &Authorizer{Auth: a, Policy: pol},
		auditor: &Auditor{Log: al},
		limiter: auth.NewRateLimiter(rl.Rate, rl.Burst),
		proxies: auth.TrustProxies(trusted),
		cache:   graph.NewCache(d.Store, d.Schema),
		refusals: audit.NewMiddleware(al, audit.Options{
			RefusalsOnly: true, RateLimitedEvery: w.cfg.Audit.RateLimitedEvery, Logger: d.Log,
			OnAnonymousRefusal: anonymousRefusals(d.Metrics),
		}),
	}, nil
}

// oidcConfig is what the verifier is built from.
func oidcConfig(o *server.OIDCConfig, pol *auth.Policy) auth.OIDCConfig {
	return auth.OIDCConfig{
		Issuer: o.Issuer, Audience: o.Audience, GroupsClaim: o.GroupsClaim, GroupRoles: pol.GroupRoles,
		InteractiveClients: o.InteractiveClients,
	}
}

// anonymousRefusals counts the refusals of callers that did not authenticate:
// the audit log holds a sample of them (ADR 0034), the counter their total.
func anonymousRefusals(reg prometheus.Registerer) func(int) {
	total := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "trica_audit_anonymous_refusals_total",
		Help: "Refusals (401, 403, 429) of requests that did not authenticate, sampled in the audit log or not.",
	}, []string{"status"})
	for _, s := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests} {
		total.WithLabelValues(strconv.Itoa(s))
	}
	if reg != nil {
		reg.MustRegister(total)
	}
	return func(status int) { total.WithLabelValues(strconv.Itoa(status)).Inc() }
}

// collectTargets loads the targets file once, for the collection component
// and for the API that lists the collectors (ADR 0055). It returns none when
// collect.targets_file is unset. A file that does not parse is an error, so
// the server does not start on it.
func (w *Wiring) collectTargets() ([]collect.Target, error) {
	w.targetsOnce.Do(func() {
		if w.cfg.Collect.TargetsFile != "" {
			w.targets, w.targetsErr = runner.LoadTargets(w.cfg.Collect.TargetsFile)
		}
	})
	return w.targets, w.targetsErr
}

func (w *Wiring) policy() (*auth.Policy, error) { return Policy(w.cfg) }

// Policy is the RBAC policy a server started with cfg enforces: the default
// policy, or the configured file, with the configured group-to-role mappings
// added. A mapping to a role that does not exist is an error: a typo must not
// silently drop or widen access. The administration commands of cmd/trica call
// it too, so that a token is minted against the policy the server will apply.
func Policy(cfg *server.Config) (*auth.Policy, error) {
	pol := auth.DefaultPolicy()
	if f := cfg.Auth.PolicyFile; f != "" {
		fh, err := os.Open(f) //nolint:gosec // the operator names the policy file
		if err != nil {
			return nil, fmt.Errorf("auth.policy_file: %w", err)
		}
		defer fh.Close()
		if pol, err = auth.ParsePolicy(fh); err != nil {
			return nil, fmt.Errorf("auth.policy_file %s: %w", f, err)
		}
	}
	known := pol.RoleNames()
	if pol.GroupRoles == nil {
		pol.GroupRoles = map[string][]string{}
	}
	for group, roles := range cfg.Auth.GroupRoles {
		for _, r := range roles {
			if !slices.Contains(known, r) {
				return nil, fmt.Errorf("auth.group_roles: group %q maps to unknown role %q", group, r)
			}
			if !slices.Contains(pol.GroupRoles[group], r) {
				pol.GroupRoles[group] = append(pol.GroupRoles[group], r)
			}
		}
	}
	return pol, nil
}

// mapMaxStale: see api.Config.MapMaxStale; a test shortens it.
var mapMaxStale = 10 * time.Second

func (w *Wiring) mountAPI(mux *http.ServeMux, d server.Deps) error {
	c, err := w.shared(d)
	if err != nil {
		return err
	}
	ls, err := w.liveSource(d)
	if err != nil {
		return err
	}
	lib := Images{Index: w.library(d)}
	targets, err := w.collectTargets()
	if err != nil {
		return err
	}
	c.chainInvalidate(d)
	ts, err := w.themeService(d)
	if err != nil {
		return err
	}
	srv, err := api.New(api.Config{Engine: d.Engine, Authorizer: c.authz, Auditor: c.auditor, Logger: d.Log, Version: w.version,
		Desk:   w.deskService(d, desk.ViaAPI, w.deskAdmin(d, c.auditor.Log)),
		Images: lib, Library: lib, Live: ls, Collectors: api.RegistryCollectors{InServer: targets},
		Graph: c.cache, MapMaxStale: mapMaxStale, Themes: themeAdmin{ts},
		HumanOnlyDecisions: w.cfg.Auth.HumanOnlyDecisions})
	if err != nil {
		return err
	}
	if d.Metrics != nil {
		d.Metrics.MustRegister(srv.SourceMetrics())
	}
	mux.Handle(api.Prefix+"/", c.proxies(c.refusals(limit(c.limiter, c.authz, refuseDeskTokens(srv.Handler()), api.TooManyRequests))))
	return nil
}

// chainInvalidate makes every commit (a batch, an approved proposal, the
// absence sweep, the deducer) mark the graph stale; the next reader (a graph
// tool call, a topology map request) reloads it. Both the MCP server and the
// topology map read it, and either may be the only one enabled.
func (c *core) chainInvalidate(d server.Deps) {
	c.invalidate.Do(func() {
		prev := d.Engine.OnCommit
		d.Engine.OnCommit = func(r reconcile.Result) {
			if prev != nil {
				prev(r)
			}
			c.cache.Invalidate()
		}
	})
}

func (w *Wiring) mountMCP(mux *http.ServeMux, d server.Deps) error {
	c, err := w.shared(d)
	if err != nil {
		return err
	}
	c.chainInvalidate(d)
	var desks mcp.Desk
	if w.cfg.Desk != nil {
		desks = w.deskEngine(d)
	}
	srv, err := mcp.New(mcp.Config{
		Desk:   desks,
		Engine: d.Engine, Authorizer: c.authz, Auditor: c.auditor, Graph: GraphAdapter{Cache: c.cache},
		Logger: d.Log, Version: w.version, DisableLocalhostProtection: w.cfg.MCP.DisableLocalhostProtection,
	})
	if err != nil {
		return err
	}
	// Only here is a token of mcp.audiences a credential.
	guard := func(h http.Handler) http.Handler {
		return allowMCPAudience(c.proxies(c.refusals(limit(c.limiter, c.authz, h, nil))))
	}
	h := guard(refuseDeskTokens(srv.Handler()))
	mux.Handle(mcp.Prefix, h)
	mux.Handle(mcp.Prefix+"/", h)
	// The desk's endpoint is the one place a token of the desk scope works. Without a desk
	// block it says so with a 404, rather than falling through to /mcp.
	deskMCP := http.NotFoundHandler()
	if desks != nil {
		deskMCP = guard(srv.DeskHandler())
	}
	mux.Handle(mcp.DeskPrefix, deskMCP)
	mux.Handle(mcp.DeskPrefix+"/", deskMCP)
	return nil
}

// runGraphRefresh (a component of the API, which serves the topology map from
// the graph even when the MCP server is disabled) marks the graph stale when another replica commits: a commit
// made elsewhere does not reach this one's OnCommit, but its notification on
// reconcile.ChangesChannel does. Every mcp.graph_refresh it also marks it
// stale, in case a notification was missed. The reload itself is lazy (next
// graph tool call), so an idle server pays nothing.
func (w *Wiring) runGraphRefresh(ctx context.Context, d server.Deps) error {
	c, err := w.shared(d)
	if err != nil {
		return err
	}
	listened := make(chan struct{})
	go func() {
		defer close(listened)
		_ = d.Store.Listen(ctx, reconcile.ChangesChannel, c.cache.Invalidate, d.Log)
	}()
	defer func() { <-listened }()
	t := time.NewTicker(w.cfg.MCP.GraphRefresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			c.cache.Invalidate()
		}
	}
}

func (w *Wiring) mountWeb(mux *http.ServeMux, d server.Deps) error {
	h, err := w.webHandler(d, false)
	if err != nil {
		return err
	}
	if !web.Built {
		d.Log.Warn("the web UI is not embedded in this build (no webui tag): / serves a placeholder page")
	}
	mux.Handle("/", h)
	return nil
}

// webHandler serves the embedded web UI, on the main listener and behind the
// portal's list of paths; portalOnly says which of the two.
func (w *Wiring) webHandler(d server.Deps, portalOnly bool) (http.Handler, error) {
	cfg := w.webConfig()
	ts, err := w.themeService(d)
	if err != nil {
		return nil, err
	}
	cfg.Theme = themeProvider{ts}
	if portalOnly {
		cfg.Inventory = &web.Inventory{}
		if inv := w.cfg.HTTP.PortalInventory; inv != nil {
			cfg.Inventory.Enabled, cfg.Inventory.MaxAge = true, int(inv.MaxAge.Seconds())
			if inv.Claim == "acr" {
				cfg.Inventory.ACRValues = strings.Join(inv.Values, " ")
			}
		}
	}
	// The portal listener says so even without a desk block: there is no console behind it.
	if dc := w.cfg.Desk; dc != nil {
		cfg.Desk = &web.Desk{PortalOnly: portalOnly, ConsoleURL: dc.ConsoleURL}
	} else if portalOnly {
		cfg.Desk = &web.Desk{PortalOnly: true}
	}
	return web.DefaultWithConfig(cfg)
}

// webConfig is what the page learns from the configuration, and what its content security
// policy allows.
func (w *Wiring) webConfig() web.Config {
	var cfg web.Config
	if o := w.cfg.Web.OIDC; o != nil {
		cfg.OIDC = &web.OIDC{Issuer: o.Issuer, ClientID: o.ClientID, Scopes: o.Scopes, Bearer: o.Bearer}
	}
	return cfg
}

// logFailure logs an error unless it is a cancellation; it is used by loops that must not stop the server for a recoverable
// failure.
func logFailure(log *slog.Logger, what string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error(what, "error", err.Error())
	}
}

// startOIDC builds the OIDC verifier and tries to discover its issuer. An issuer that does
// not answer does not stop the server (#57): API tokens keep working and a JWT is answered
// 503 until a later discovery succeeds. A discovery document that contradicts the
// configuration (another issuer, a jwks_uri over http) still stops it: no retry fixes that.
func startOIDC(log *slog.Logger, cfg auth.OIDCConfig) (*auth.Verifier, error) {
	v, err := auth.NewLazyVerifier(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := v.Discover(ctx); err != nil {
		if !errors.Is(err, auth.ErrIssuerUnreachable) {
			return nil, err
		}
		log.Warn("OIDC issuer unreachable at start: JWTs get a 503 until it is discovered, API tokens work",
			"issuer", cfg.Issuer, "error", err.Error())
	}
	return v, nil
}
