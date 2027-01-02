package wiring

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/deskapi"
	"github.com/graalsystems/trica/internal/server"
)

// portalHandler is everything the portal listener serves (ADR 0079): the API routes marked
// Portal, for a caller who signed in through OIDC, and the declared web paths.
//
// Its Authorizer has no token store, so an API token is refused (401) by the same code that
// refuses any credential of a source that is not configured. The API server behind it is
// built with what the portal routes need and nothing more: what a route added to the portal
// depends on has to be given here too.
func (w *Wiring) portalHandler(d server.Deps) (http.Handler, error) {
	c, err := w.shared(d)
	if err != nil {
		return nil, err
	}
	pol := c.authz.Policy
	authz := &Authorizer{Auth: &auth.Authenticator{OIDC: c.authz.Auth.OIDC, Policy: pol, Logger: d.Log}, Policy: pol}
	cfg := api.Config{Engine: d.Engine, Authorizer: authz, Auditor: c.auditor, Logger: d.Log, Version: w.version,
		Desk: w.deskService(d, desk.ViaPortal, deskapi.Admin{})}
	if inv := w.cfg.HTTP.PortalInventory; inv != nil {
		// What the declared inventory routes depend on, and nothing more: no live overlay,
		// no collectors, no themes. The graph is polled by the requests that read it: this
		// role listens to no commit (ADR 0085).
		lib := Images{Index: w.library(d)}
		cfg.Images, cfg.Library = lib, lib
		cfg.Graph, cfg.MapMaxStale, cfg.GraphPolled = c.cache, mapMaxStale, true
		cfg.PortalInventory = portalInventory(inv)
	} else {
		d.Log.Warn("portal: inventory not served, http.portal_inventory is not configured", "source", "portal")
	}
	srv, err := api.New(cfg)
	if err != nil {
		return nil, err
	}
	var ui http.Handler
	if !w.cfg.Web.Disabled {
		if ui, err = w.webHandler(d, true); err != nil {
			return nil, err
		}
	}
	gate := api.PortalGate(c.proxies(c.refusals(limit(c.limiter, authz, srv.PortalHandler(), api.TooManyRequests))), ui)
	return api.PortalSecurity(w.webConfig().CSP(), gate), nil
}

// portalInventory is the API's form of http.portal_inventory.
func portalInventory(c *server.PortalInventoryConfig) *api.PortalInventory {
	return &api.PortalInventory{Claim: c.Claim, Values: c.Values, MaxAge: c.MaxAge, MaxTokenLifetime: c.MaxTokenLifetime, MaxPage: c.MaxPage,
		PerPerson:  api.LimitBucket{Rate: c.RateLimit.PerPerson.Rate, Burst: c.RateLimit.PerPerson.Burst},
		PerAddress: api.LimitBucket{Rate: c.RateLimit.PerAddress.Rate, Burst: c.RateLimit.PerAddress.Burst}}
}

// portalComponents is all the portal role runs (ADR 0080): the portal listener, and the
// theme its pages are drawn with. Nothing is mounted on http.addr, which keeps the probes
// and the metrics only. It is a list of its own, not the full one filtered: a component
// added to the server is not in the portal role until somebody adds it here.
func (w *Wiring) portalComponents() []server.Component {
	cs := []server.Component{{Name: "portal", Run: w.runPortal}}
	if !w.cfg.Web.Disabled {
		cs = append(cs, server.Component{Name: "theme", Run: w.runTheme})
	}
	return cs
}

// runPortal serves the portal on http.portal_addr, a listener of its own: what faces the
// users of the portal reaches this port and no other, so the console, the inventory API,
// MCP, the probes and the metrics are not there to be reached, whatever host name or path a
// proxy sends (ADR 0079). Failing to listen stops the server.
func (w *Wiring) runPortal(ctx context.Context, d server.Deps) error {
	h, err := w.portalHandler(d)
	if err != nil {
		return err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", w.cfg.HTTP.PortalAddr)
	if err != nil {
		return fmt.Errorf("portal listen: %w", err)
	}
	// Without DisableGeneralOptionsHandler, net/http itself answers "OPTIONS *".
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, DisableGeneralOptionsHandler: true}
	w.portalAddr.Store(ln.Addr().String())
	d.Log.Info("portal listening", "addr", ln.Addr().String())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return fmt.Errorf("portal: %w", err)
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), w.cfg.HTTP.ShutdownTimeout)
	defer cancel()
	err = srv.Shutdown(shutCtx)
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) {
		err = errors.Join(err, serveErr)
	}
	return err
}
