package web

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Bearer values: which token of the authorisation-code exchange the page
// sends to the API. The server verifies either (ADR 0013); the choice depends
// on which one carries the audience the API is configured to accept.
const (
	BearerAccessToken = "access_token"
	BearerIDToken     = "id_token"
)

// Config is what the page learns at start-up from GET /ui-config.json.
// Nothing in it is secret: the browser is a public OIDC client (ADR 0019).
type Config struct {
	// OIDC enables "Sign in with SSO" (authorisation code with PKCE). Nil
	// leaves the pasted API token as the only way in.
	OIDC *OIDC `json:"oidc"`
	// Theme is the look in force (ADR 0054). Nil serves the application as
	// built: no link, no /theme. Never sent to the page.
	Theme ThemeProvider `json:"-"`
	// Desk tells the page of the service desk. Nil: the server has none, and the
	// key is absent.
	Desk *Desk `json:"desk,omitempty"`
	// Inventory tells the portal page whether the inventory is served at this address and
	// which sign-in it takes (ADR 0085). Nil on the console: the key is absent.
	Inventory *Inventory `json:"inventory,omitempty"`
}

// Inventory is what the page needs to know of the inventory on the portal listener. Nothing
// in it is secret: it is what a 403 strong_authentication_required says.
type Inventory struct {
	Enabled bool `json:"enabled"`
	// ACRValues are the accepted acr values, space separated, as the acr_values parameter of
	// an authorisation request takes them; empty when the proof is read from amr.
	ACRValues string `json:"acr_values"`
	// MaxAge is the oldest sign-in accepted, in seconds; 0 when none is required.
	MaxAge int `json:"max_age"`
}

// Desk is what the page needs to know of the service desk (ADR 0074).
type Desk struct {
	// PortalOnly is set on the portal listener (ADR 0079): there is no console behind
	// this address, so every page leads to the portal.
	PortalOnly bool `json:"portal_only"`
	// ConsoleURL is where the console is, for the portal to link to; may be empty.
	ConsoleURL string `json:"console_url"`
}

// OIDC describes the public client the page signs in with.
type OIDC struct {
	// Issuer is the exact `iss` of the provider, an https URL. The page reads
	// <Issuer>/.well-known/openid-configuration itself, and the
	// Content-Security-Policy lets it talk to this origin and no other.
	Issuer string `json:"issuer"`
	// ClientID is the id of the public client registered for the UI. There is
	// no client secret: a secret in a browser is not a secret.
	ClientID string `json:"client_id"`
	// Scopes requested; "openid profile email" when empty. "openid" is always
	// added.
	Scopes []string `json:"scopes"`
	// Bearer is the token sent to the API: BearerAccessToken (default) or
	// BearerIDToken.
	Bearer string `json:"bearer"`
}

// normalised validates the configuration and fills the defaults.
func (c Config) normalised() (Config, error) {
	// The page makes a link of it: nothing but a web address.
	if c.Desk != nil && c.Desk.ConsoleURL != "" {
		u, err := url.Parse(c.Desk.ConsoleURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return c, fmt.Errorf("web: desk console_url %q must be an http or https URL without credentials", c.Desk.ConsoleURL)
		}
	}
	if c.OIDC == nil {
		return c, nil
	}
	o := *c.OIDC
	u, err := url.Parse(o.Issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("web: oidc issuer %q must be an https URL without credentials, query or fragment", o.Issuer)
	}
	if strings.TrimSpace(o.ClientID) == "" {
		return c, errors.New("web: oidc client_id is required")
	}
	if len(o.Scopes) == 0 {
		o.Scopes = []string{"profile", "email"}
	}
	for _, s := range o.Scopes {
		if s == "" || strings.ContainsAny(s, " \t\r\n\"") {
			return c, fmt.Errorf("web: oidc scope %q is not a scope token", s)
		}
	}
	if !slices.Contains(o.Scopes, "openid") {
		o.Scopes = append([]string{"openid"}, o.Scopes...)
	}
	switch o.Bearer {
	case "":
		o.Bearer = BearerAccessToken
	case BearerAccessToken, BearerIDToken:
	default:
		return c, fmt.Errorf("web: oidc bearer %q must be %q or %q", o.Bearer, BearerAccessToken, BearerIDToken)
	}
	c.OIDC = &o
	return c, nil
}

// CSP is the Content-Security-Policy of the pages of this configuration, for the headers of a
// listener that also answers what is not a page.
func (c Config) CSP() string {
	n, err := c.normalised()
	if err != nil {
		return ContentSecurityPolicy
	}
	return n.csp()
}

// csp is the Content-Security-Policy for this configuration: the default
// policy, plus the issuer's origin in connect-src when single sign-on is on
// (the page fetches the discovery document and exchanges the code there).
func (c Config) csp() string {
	if c.OIDC == nil {
		return ContentSecurityPolicy
	}
	u, _ := url.Parse(c.OIDC.Issuer) // validated by normalised
	return strings.Replace(ContentSecurityPolicy, "connect-src 'self'", "connect-src 'self' "+u.Scheme+"://"+u.Host, 1)
}
