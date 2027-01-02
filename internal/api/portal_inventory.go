package api

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/auth"
)

// The inventory on the portal listener (ADR 0087). The routes below are the only ones of the
// inventory served there; they are read only. A route is not public until it is named here and
// its path is in PortalPaths(): a test keeps the two in step.

// Inventory marks what the public listener does with an inventory route.
type inventoryMark struct {
	// limited routes consume the person and address buckets.
	limited bool
	// journal is the entry a successful call leaves: journalRead or journalSearch.
	journal string
}

// Audit actions of the public inventory.
const (
	journalRead    = "inventory.read"
	journalSearch  = "inventory.search"
	journalRefused = "inventory.refused"
)

// publicInventory is the declared list of D1, by operation id.
var publicInventory = map[string]inventoryMark{
	"getSchema":           {},
	"getSchemaType":       {},
	"listObjects":         {limited: true, journal: journalSearch},
	"getObject":           {journal: journalRead},
	"getObjectProvenance": {journal: journalRead},
	"getObjectHistory":    {journal: journalRead},
	"getObjectSeries":     {journal: journalRead},
	"getObjectSeriesKeys": {},
	"getObjectRelations":  {},
	"getPlacementHistory": {journal: journalRead},
	"getObjectFaces":      {},
	"getObjectAirflow":    {},
	"getObjectTimeline":   {journal: journalRead},
	"listRelations":       {limited: true, journal: journalSearch},
	"search":              {limited: true, journal: journalSearch},
	"getTopologyMap":      {},
	"getApplicationMap":   {},
	"getImpact":           {limited: true, journal: journalSearch},
	"getRackContents":     {},
	"getRackRemoved":      {},
	"getDeviceTypeImage":  {},
}

// LimitBucket is a token bucket: Burst requests at once, Rate per second sustained.
type LimitBucket struct {
	Rate  float64
	Burst int
}

// PortalInventory configures the reading of the inventory on the portal listener. Nil in
// Config: the routes are not served there (404).
type PortalInventory struct {
	// Claim is "acr" (a string) or "amr" (a list); Values are the accepted proofs.
	Claim  string
	Values []string
	// MaxAge, when positive, requires auth_time and refuses an older sign-in.
	MaxAge time.Duration
	// MaxTokenLifetime bounds exp - iat: a longer token, or one without iat, is refused.
	MaxTokenLifetime time.Duration
	// PerPerson and PerAddress are the buckets of the limited routes; MaxPage caps limit.
	PerPerson, PerAddress LimitBucket
	MaxPage               int
}

// authTimeSkew is how far ahead of the server's clock an auth_time may be.
const authTimeSkew = time.Minute

// CodeStrongAuthentication is the problem code that tells a page to ask the person for a
// stronger proof.
const CodeStrongAuthentication = "strong_authentication_required"

type inventoryState struct {
	cfg       PortalInventory
	perPerson *auth.RateLimiter
	perAddr   *auth.RateLimiter
}

func newInventoryState(cfg PortalInventory, now func() time.Time) *inventoryState {
	if cfg.MaxPage < 1 {
		cfg.MaxPage = 100
	}
	st := &inventoryState{cfg: cfg,
		perPerson: auth.NewRateLimiter(cfg.PerPerson.Rate, cfg.PerPerson.Burst),
		perAddr:   auth.NewRateLimiter(cfg.PerAddress.Rate, cfg.PerAddress.Burst)}
	st.perPerson.Now, st.perAddr.Now = now, now
	return st
}

// markInventory sets the Portal and Inventory flags of the routes of the declared list.
func markInventory(routes []route) {
	for i := range routes {
		if _, ok := publicInventory[routes[i].ID]; ok {
			routes[i].Portal, routes[i].Inventory = true, true
		}
	}
}

// publicRoute is rt as the portal listener serves it: the authentication is the route's, the
// checks of D4 run first in the handler, and a success is journaled. The route needs no action
// of the wrapper: the gate asks for read itself, so that the refusal is one for every path.
func (s *Server) publicRoute(rt route) route {
	mark := publicInventory[rt.ID]
	inner := rt.H
	rt.Action = ActionAny
	rt.H = func(c *call) error {
		if err := s.inventoryGate(c, mark); err != nil {
			return err
		}
		c.count = -1
		if err := inner(c); err != nil {
			return err
		}
		s.journalRead(c, mark)
		return nil
	}
	return rt
}

// refusal is a refusal of the gate, with the reason that goes to the journal only.
func (s *Server) refusal(c *call, he *httpError, reason string) *httpError {
	e := AuditEntry{At: s.now().UTC(), Actor: c.p.Subject, Kind: c.p.Kind, Action: journalRefused, Target: c.r.URL.Path,
		Outcome: OutcomeDenied, Details: map[string]any{"source": "portal", "method": c.r.Method, "status": he.status, "reason": reason}}
	if err := s.audit.Record(c.ctx(), e); err != nil {
		s.log.Error("api: audit record failed", slog.String("action", e.Action), slog.String("actor", e.Actor), slog.Any("error", err))
	}
	return he
}

// inventoryGate is the order of D4, after authentication. Nothing before the role check looks
// at the path's id, so a refusal is the same for an object that exists and one that does not.
func (s *Server) inventoryGate(c *call, mark inventoryMark) error {
	inv := s.inv
	p := c.p
	if p.Kind != KindUser || !p.Interactive {
		return s.refusal(c, newErr(http.StatusUnauthorized, "unauthenticated", "authentication is required"), "not an interactive person")
	}
	if !s.auth.Allow(p, ActionRead, "", "") {
		return s.refusal(c, inventoryForbidden(), "no read role")
	}
	if reason := inv.proofFault(p.Proof, s.now()); reason != "" {
		he := forbidden("a stronger sign-in is required to read the inventory")
		he.code, he.acrValues, he.maxAge = CodeStrongAuthentication, strings.Join(inv.cfg.Values, " "), int(inv.cfg.MaxAge.Seconds())
		return s.refusal(c, he, reason)
	}
	if mark.limited {
		person, addr := p.Subject, auth.ClientAddr(c.r)
		for i, l := range []struct {
			lim *auth.RateLimiter
			key string
		}{{inv.perPerson, person}, {inv.perAddr, addr}} {
			if ok, wait := l.lim.Allow(l.key); !ok {
				if i == 1 {
					// The address refused: the person's token was not spent on a request that did not run.
					inv.perPerson.Refund(person)
				}
				c.w.Header().Set("Retry-After", strconv.Itoa(max(int(math.Ceil(wait.Seconds())), 1)))
				he := newErr(http.StatusTooManyRequests, "rate-limited", "rate limit exceeded; retry after the Retry-After delay")
				he.code = "rate_limited"
				return s.refusal(c, he, "inventory rate limit")
			}
		}
	}
	inv.clampLimit(c.r)
	return nil
}

// inventoryForbidden is the one refusal of whoever may not read the inventory: the same for
// every path and every id, so that it says nothing of what exists.
func inventoryForbidden() *httpError {
	he := forbidden("the inventory is not open to this account")
	he.noInstance = true
	return he
}

// proofFault says why p's proof does not open the inventory, or "" when it does. Whatever
// cannot be read is a fault: the gate fails closed.
func (inv *inventoryState) proofFault(pr Proof, now time.Time) string {
	cfg := inv.cfg
	var proved bool
	switch cfg.Claim {
	case "acr":
		proved = pr.ACR != "" && slices.Contains(cfg.Values, pr.ACR)
	case "amr":
		proved = slices.ContainsFunc(pr.AMR, func(m string) bool { return m != "" && slices.Contains(cfg.Values, m) })
	}
	switch {
	case !proved:
		return "no accepted " + cfg.Claim
	case cfg.MaxAge > 0 && (pr.AuthTime.IsZero() || now.Sub(pr.AuthTime) > cfg.MaxAge || pr.AuthTime.Sub(now) > authTimeSkew):
		return "sign-in too old, or auth_time missing"
	case pr.IssuedAt.IsZero() || pr.ExpiresAt.IsZero() || pr.ExpiresAt.Sub(pr.IssuedAt) > cfg.MaxTokenLifetime:
		return "token lives longer than max_token_lifetime, or has no iat"
	}
	return ""
}

// clampLimit caps the page size a request asks for at max_page; the answer echoes the limit
// applied. A value that is not an integer is left for the handler to refuse.
func (inv *inventoryState) clampLimit(r *http.Request) {
	q := r.URL.Query()
	v := q.Get("limit")
	if v != "" {
		if n, err := strconv.Atoi(v); err != nil || n <= inv.cfg.MaxPage {
			return
		}
	} else if DefaultLimit <= inv.cfg.MaxPage {
		return
	}
	q.Set("limit", strconv.Itoa(inv.cfg.MaxPage))
	r.URL.RawQuery = q.Encode()
}

// journalRead records what a successful public read leaves in the journal. A failure to
// record is logged; it does not fail the read.
func (s *Server) journalRead(c *call, mark inventoryMark) {
	if mark.journal == "" {
		return
	}
	d := map[string]any{"source": "portal"}
	target := c.r.PathValue("id")
	if mark.journal == journalSearch {
		// The text of a query can name anything: only a prefix of its hash is kept.
		q := c.r.URL.Query()
		// The whole canonical query (sorted keys), so that two different listings differ.
		sum := sha256.Sum256([]byte(c.r.URL.Path + "?" + q.Encode()))
		d["query_sha256"] = hex.EncodeToString(sum[:])[:16]
		if c.count >= 0 {
			d["count"] = c.count
		}
		target = "search"
	}
	e := AuditEntry{At: s.now().UTC(), Actor: c.p.Subject, Kind: c.p.Kind, Action: mark.journal, Target: target, Outcome: OutcomeOK, Details: d}
	if err := s.audit.Record(c.ctx(), e); err != nil {
		s.log.Error("api: audit record failed", slog.String("action", e.Action), slog.String("actor", e.Actor), slog.Any("error", err))
	}
}
