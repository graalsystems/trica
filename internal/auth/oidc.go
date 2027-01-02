package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Verifier errors. ErrTokenInvalid is a bad credential: the client only ever sees a 401, the
// reason goes to the audit log. ErrIssuerUnreachable is not about the credential: discovery
// could not reach the issuer, and the client gets a 503 (the credential may be valid).
var (
	ErrTokenInvalid      = errors.New("auth: invalid credential")
	ErrIssuerUnreachable = errors.New("auth: oidc issuer unreachable")
)

const (
	maxDocBytes        = 1 << 20
	defaultLeeway      = 30 * time.Second
	defaultMinRefresh  = 30 * time.Second
	defaultGroupsClaim = "groups"
)

// OIDCConfig configures a Verifier.
type OIDCConfig struct {
	// Issuer is the exact `iss` value, an https URL; discovery is at
	// Issuer + "/.well-known/openid-configuration".
	Issuer string
	// Audience lists the accepted `aud` values (the client id of trica, the API audience).
	// At least one is required: a token minted for another service is not ours.
	Audience []string
	// MCPAudience lists `aud` values accepted on the MCP endpoints only: a token that has
	// one of them and none of Audience is refused unless the request's context allows it
	// (AllowMCPAudience), and is never interactive. It is the audience of a token exchanged
	// for a person to talk to the MCP server, which must not become a REST caller.
	MCPAudience []string
	// Algorithms is the allow-list; RS256 and ES256 when empty. Only those two are accepted
	// at all, so "none" and HMAC algorithms can never be enabled by configuration.
	Algorithms []string
	// GroupsClaim is the claim holding the user's groups; "groups" when empty.
	GroupsClaim string
	// GroupRoles maps a group to RBAC roles (Policy.GroupRoles).
	GroupRoles map[string][]string
	// InteractiveClients are the client ids a person signs in to by hand (the web UI). A
	// token is Interactive only when it was issued to one of them; with none, no token is,
	// and nothing else changes. With at least one, ID tokens are refused: they say who
	// signed in, they are not a credential of the API.
	InteractiveClients []string
	// Leeway tolerates clock skew on exp, nbf and iat; 30 s when zero.
	Leeway time.Duration
	// MinRefreshInterval bounds JWKS refreshes triggered by unknown key ids, so a stream of
	// forged kids cannot turn the verifier into a request amplifier; 30 s when zero.
	MinRefreshInterval time.Duration
	// HTTPClient fetches the discovery document and the JWKS; a 10 s-timeout client when nil.
	HTTPClient *http.Client
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// Verifier validates bearer JWTs (ID or access tokens) issued by one OIDC provider.
//
// It checks, in order: the algorithm against an allow-list before any key is touched, the
// signature against the issuer's JWKS, then iss, aud, exp (required), nbf and iat.
type Verifier struct {
	cfg     OIDCConfig
	algs    []jose.SignatureAlgorithm
	client  *http.Client
	jwksURL string

	discoverMu    sync.Mutex // serialises discoveries
	refreshMu     sync.Mutex // serialises JWKS refreshes
	mu            sync.Mutex // guards jwksURL, keys, lastRefresh, lastDiscovery, fetches
	keys          map[string]jose.JSONWebKey
	lastRefresh   time.Time
	lastDiscovery time.Time
	fetches       int
}

// NewVerifier performs discovery and returns a verifier. The JWKS is fetched on first use.
func NewVerifier(ctx context.Context, cfg OIDCConfig) (*Verifier, error) {
	v, err := NewLazyVerifier(cfg)
	if err != nil {
		return nil, err
	}
	if err := v.Discover(ctx); err != nil {
		return nil, err
	}
	return v, nil
}

// NewLazyVerifier checks the configuration and returns a verifier that has not discovered
// its issuer yet: Verify discovers it on first use, and retries at most every
// MinRefreshInterval while the issuer does not answer. A server can then start, and serve
// API tokens, while its identity provider is down.
func NewLazyVerifier(cfg OIDCConfig) (*Verifier, error) {
	if err := requireHTTPS(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("auth: oidc issuer: %w", err)
	}
	if len(cfg.Audience) == 0 {
		return nil, errors.New("auth: oidc: at least one audience is required")
	}
	v := &Verifier{cfg: cfg, client: cfg.HTTPClient, keys: map[string]jose.JSONWebKey{}}
	if v.client == nil {
		v.client = &http.Client{Timeout: 10 * time.Second}
	}
	if v.cfg.GroupsClaim == "" {
		v.cfg.GroupsClaim = defaultGroupsClaim
	}
	if v.cfg.Leeway == 0 {
		v.cfg.Leeway = defaultLeeway
	}
	if v.cfg.MinRefreshInterval == 0 {
		v.cfg.MinRefreshInterval = defaultMinRefresh
	}
	names := cfg.Algorithms
	if len(names) == 0 {
		names = []string{string(jose.RS256), string(jose.ES256)}
	}
	for _, n := range names {
		switch a := jose.SignatureAlgorithm(n); a {
		case jose.RS256, jose.ES256:
			v.algs = append(v.algs, a)
		default:
			return nil, fmt.Errorf("auth: oidc: algorithm %q is not allowed (RS256, ES256 only)", n)
		}
	}
	return v, nil
}

// Discover fetches the discovery document and records the JWKS URL. An issuer that does not
// answer, or answers with an error status, gives ErrIssuerUnreachable; a document that does
// not match the configuration gives another error, which no retry will fix.
func (v *Verifier) Discover(ctx context.Context) error {
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := v.getJSON(ctx, strings.TrimSuffix(v.cfg.Issuer, "/")+"/.well-known/openid-configuration", &doc); err != nil {
		return fmt.Errorf("%w: discovery: %w", ErrIssuerUnreachable, err)
	}
	if doc.Issuer != v.cfg.Issuer {
		return fmt.Errorf("auth: oidc discovery: issuer %q does not match the configured %q", doc.Issuer, v.cfg.Issuer)
	}
	if err := requireHTTPS(doc.JWKSURI); err != nil {
		return fmt.Errorf("auth: oidc discovery: jwks_uri: %w", err)
	}
	v.mu.Lock()
	v.jwksURL = doc.JWKSURI
	v.mu.Unlock()
	return nil
}

// Discovered reports whether the issuer has been discovered.
func (v *Verifier) Discovered() bool { return v.jwks() != "" }

func (v *Verifier) jwks() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.jwksURL
}

// discovered makes sure the issuer is discovered before a key is looked up. Attempts are
// bounded by MinRefreshInterval, like JWKS refreshes, so that a stream of requests while the
// issuer is down does not become a stream of requests to it.
func (v *Verifier) discovered(ctx context.Context) error {
	if v.Discovered() {
		return nil
	}
	v.discoverMu.Lock()
	defer v.discoverMu.Unlock()
	if v.Discovered() { // discovered while we waited
		return nil
	}
	v.mu.Lock()
	tooSoon := !v.lastDiscovery.IsZero() && v.now().Sub(v.lastDiscovery) < v.cfg.MinRefreshInterval
	if !tooSoon {
		v.lastDiscovery = v.now()
	}
	v.mu.Unlock()
	if tooSoon {
		return fmt.Errorf("%w: not discovered yet, retried at most every %s", ErrIssuerUnreachable, v.cfg.MinRefreshInterval)
	}
	return v.Discover(ctx)
}

func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%q is not an https URL", raw)
	}
	return nil
}

func (v *Verifier) now() time.Time {
	if v.cfg.Now != nil {
		return v.cfg.Now()
	}
	return time.Now()
}

func (v *Verifier) getJSON(ctx context.Context, u string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxDocBytes)).Decode(dst)
}

// JWKSFetches returns how many times the JWKS was fetched; tests and metrics use it.
func (v *Verifier) JWKSFetches() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.fetches
}

// cached returns the cached key for kid.
func (v *Verifier) cached(kid string) (*jose.JSONWebKey, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k, ok := v.keys[kid]
	return &k, ok
}

// key returns the signing key for kid. On an unknown kid it refreshes the JWKS once (the
// issuer may have rotated), at most every MinRefreshInterval. Concurrent callers wait for
// the one refresh in flight instead of each issuing their own, and cache hits never wait.
func (v *Verifier) key(ctx context.Context, kid string) (*jose.JSONWebKey, error) {
	if k, ok := v.cached(kid); ok {
		return k, nil
	}
	v.refreshMu.Lock()
	defer v.refreshMu.Unlock()
	if k, ok := v.cached(kid); ok { // refreshed while we waited
		return k, nil
	}
	v.mu.Lock()
	tooSoon := !v.lastRefresh.IsZero() && v.now().Sub(v.lastRefresh) < v.cfg.MinRefreshInterval
	if !tooSoon {
		v.lastRefresh = v.now()
		v.fetches++
	}
	v.mu.Unlock()
	if tooSoon {
		return nil, fmt.Errorf("%w: unknown key id", ErrTokenInvalid)
	}
	var set jose.JSONWebKeySet
	if err := v.getJSON(ctx, v.jwks(), &set); err != nil {
		return nil, fmt.Errorf("auth: oidc jwks: %w", err)
	}
	keys := make(map[string]jose.JSONWebKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.KeyID != "" && k.Valid() && k.IsPublic() && (k.Use == "" || k.Use == "sig") {
			keys[k.KeyID] = k
		}
	}
	v.mu.Lock()
	v.keys = keys
	v.mu.Unlock()
	if k, ok := v.cached(kid); ok {
		return k, nil
	}
	return nil, fmt.Errorf("%w: unknown key id", ErrTokenInvalid)
}

type mcpAudienceKey struct{}

// AllowMCPAudience returns ctx for a request to an MCP endpoint, where a token of an
// audience of OIDCConfig.MCPAudience is accepted.
func AllowMCPAudience(ctx context.Context) context.Context {
	return context.WithValue(ctx, mcpAudienceKey{}, true)
}

// Verify validates a bearer JWT and returns the user principal.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Principal, error) {
	// The allow-list is applied while parsing, before any key is looked up: "none" and
	// HS256 never get as far as a signature check.
	tok, err := jwt.ParseSigned(raw, v.algs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTokenInvalid, err)
	}
	if len(tok.Headers) != 1 {
		return nil, fmt.Errorf("%w: exactly one signature expected", ErrTokenInvalid)
	}
	kid := tok.Headers[0].KeyID
	if kid == "" {
		return nil, fmt.Errorf("%w: missing key id", ErrTokenInvalid)
	}
	if err := v.discovered(ctx); err != nil {
		return nil, err
	}
	key, err := v.key(ctx, kid)
	if err != nil {
		return nil, err
	}
	if key.Algorithm != "" && key.Algorithm != tok.Headers[0].Algorithm {
		return nil, fmt.Errorf("%w: key %q is for %s, token uses %s", ErrTokenInvalid, kid, key.Algorithm, tok.Headers[0].Algorithm)
	}
	var std jwt.Claims
	var all map[string]any
	if err := tok.Claims(key.Key, &std, &all); err != nil {
		return nil, fmt.Errorf("%w: signature: %w", ErrTokenInvalid, err)
	}
	if std.Expiry == nil {
		return nil, fmt.Errorf("%w: no exp claim", ErrTokenInvalid)
	}
	if std.Subject == "" {
		return nil, fmt.Errorf("%w: no sub claim", ErrTokenInvalid)
	}
	err = std.ValidateWithLeeway(jwt.Expected{
		Issuer:      v.cfg.Issuer,
		AnyAudience: slices.Concat(v.cfg.Audience, v.cfg.MCPAudience),
		Time:        v.now(),
	}, v.cfg.Leeway)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTokenInvalid, err)
	}
	// Closed by default: only a request that says it is for an MCP endpoint takes a token
	// of an MCP audience.
	mcpOnly := !slices.ContainsFunc(v.cfg.Audience, std.Audience.Contains)
	if mcpOnly && ctx.Value(mcpAudienceKey{}) == nil {
		return nil, fmt.Errorf("%w: the audience is accepted on the MCP endpoints only", ErrTokenInvalid)
	}
	if len(v.cfg.InteractiveClients) > 0 && isIDToken(all) {
		return nil, fmt.Errorf("%w: an ID token is not an API credential", ErrTokenInvalid)
	}
	groups := claimStrings(all[v.cfg.GroupsClaim])
	p := &Principal{
		Subject:     "user:" + std.Subject,
		Kind:        KindUser,
		Groups:      groups,
		Roles:       v.rolesFor(groups),
		Name:        claimString(all["name"]),
		ClientID:    authorisedParty(all, std.Audience),
		OAuthScopes: oauthScopes(all),
		ACR:         claimString(all["acr"]),
		AMR:         claimList(all["amr"]),
		AuthTime:    claimTime(all["auth_time"]),
		ExpiresAt:   std.Expiry.Time(),
	}
	if std.IssuedAt != nil {
		p.IssuedAt = std.IssuedAt.Time()
	}
	if verified, _ := all["email_verified"].(bool); verified {
		p.Email = strings.ToLower(strings.TrimSpace(claimString(all["email"])))
	}
	if act, ok := all["act"]; ok {
		p.Delegated = true
		if m, ok := act.(map[string]any); ok {
			p.Actor = claimString(m["sub"])
		}
	}
	p.Interactive = !mcpOnly && v.interactive(p)
	return p, nil
}

// interactive is the rule of ADR 0013: a verified e-mail, issued to an interactive client,
// nobody acting for the subject, and no offline access (a token that outlives the session is
// a program's, not a person's). Every condition that cannot be read says no.
func (v *Verifier) interactive(p *Principal) bool {
	return p.Email != "" &&
		p.ClientID != "" && slices.Contains(v.cfg.InteractiveClients, p.ClientID) &&
		!p.Delegated &&
		!slices.Contains(p.OAuthScopes, "offline_access")
}

// isIDToken recognises an ID token by what only an ID token carries: the typ claim "ID"
// (Keycloak) or the at_hash or c_hash of OpenID Connect Core. An issuer that marks its ID
// tokens with none of these is told apart by the audience alone.
func isIDToken(claims map[string]any) bool {
	if strings.EqualFold(claimString(claims["typ"]), "ID") {
		return true
	}
	_, atHash := claims["at_hash"]
	_, cHash := claims["c_hash"]
	return atHash || cHash
}

// authorisedParty is azp or, without that claim, the only audience. An azp that is present
// and not a string names nobody: it does not fall back to the audience.
func authorisedParty(claims map[string]any, aud jwt.Audience) string {
	if azp, ok := claims["azp"]; ok {
		return claimString(azp)
	}
	if len(aud) == 1 {
		return aud[0]
	}
	return ""
}

// oauthScopes reads scope (a space-separated string, RFC 8693) and scp (a string or a list).
func oauthScopes(claims map[string]any) []string {
	var out []string
	for _, name := range []string{"scope", "scp"} {
		for _, s := range claimStrings(claims[name]) {
			out = append(out, strings.Fields(s)...)
		}
	}
	return out
}

// claimString reads a string claim; other types give "".
func claimString(v any) string {
	s, _ := v.(string)
	return s
}

// claimList reads a claim that must be a JSON array of strings (amr). A string, a number or a
// list with an element that is not a string is no list: nothing is read from it.
func claimList(v any) []string {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

// claimTime reads a NumericDate (seconds since the epoch); anything else is the zero time.
func claimTime(v any) time.Time {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return time.Unix(int64(x), 0)
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return time.Unix(n, 0)
		}
	}
	return time.Time{}
}

func (v *Verifier) rolesFor(groups []string) []string {
	var roles []string
	for _, g := range groups {
		for _, r := range v.cfg.GroupRoles[g] {
			if !slices.Contains(roles, r) {
				roles = append(roles, r)
			}
		}
	}
	return roles
}

// claimStrings reads a claim that is a string or an array of strings; other types give nil.
func claimStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
