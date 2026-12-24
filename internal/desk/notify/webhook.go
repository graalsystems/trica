package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/collect"
)

// How a delivery proves where it comes from.
const (
	AuthBearer = "bearer"
	AuthHMAC   = "hmac"
)

// Phases of a ticket a webhook can be told about.
var phases = []string{"created", "approved", "reopened", "resolved", "rejected", "cancelled", "closed"}

// Webhook is one destination of desk.webhooks.
type Webhook struct {
	// Name tells the destinations apart, in logs and in the outbox.
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
	// Auth is bearer (the secret is the token) or hmac (the secret signs the body).
	Auth string `yaml:"auth"`
	// Secret is a reference (file: or env:), never the value.
	Secret collect.Secret `yaml:"secret"`
	// Header carries the proof: Authorization with bearer, X-Signature-256 with hmac.
	Header string `yaml:"header"`
	// Events, Kinds and Types narrow what is sent; empty: all.
	Events []string `yaml:"events"`
	Kinds  []string `yaml:"kinds"`
	Types  []string `yaml:"types"`
	// CAFile holds the authorities that signed the receiver's certificate, when the
	// system's do not.
	CAFile string `yaml:"ca_file"`
}

var (
	webhookName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	headerName  = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	// Headers the delivery sets itself.
	reserved = []string{"content-type", "content-length", "host", "idempotency-key", "user-agent"}
)

// ValidateWebhooks checks desk.webhooks. Its errors quote no URL and no secret.
func ValidateWebhooks(hooks []Webhook) error {
	seen := map[string]bool{}
	for i, h := range hooks {
		bad := func(what string) error { return fmt.Errorf("desk.webhooks[%d]: %s", i, what) }
		if !webhookName.MatchString(h.Name) || seen[h.Name] {
			return bad("name is required, unique, of lower-case letters, digits, - and _")
		}
		seen[h.Name] = true
		u, err := url.Parse(h.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return bad("url must be https, without credentials")
		}
		if h.Auth != AuthBearer && h.Auth != AuthHMAC {
			return bad("auth is bearer or hmac")
		}
		if s := string(h.Secret); !strings.HasPrefix(s, "file:") && !strings.HasPrefix(s, "env:") {
			return bad("secret is a reference (file: or env:), never the value")
		}
		if h.Header != "" && (!headerName.MatchString(h.Header) || slices.Contains(reserved, strings.ToLower(h.Header))) {
			return bad("header is not a header name the delivery leaves free")
		}
		for _, e := range h.Events {
			if !slices.Contains(phases, e) {
				return bad("events are " + strings.Join(phases, ", "))
			}
		}
		for _, k := range h.Kinds {
			if k != "request" && k != "incident" {
				return bad("kinds are request, incident")
			}
		}
	}
	return nil
}

// Wants says whether a destination is told about this.
func (h *Webhook) Wants(phase, kind, typeKey string) bool {
	in := func(list []string, v string) bool { return len(list) == 0 || slices.Contains(list, v) }
	return in(h.Events, phase) && in(h.Kinds, kind) && in(h.Types, typeKey)
}

// StatusError is the answer of a receiver that is not a 2xx. Nothing of its body is kept.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("webhook: status %d", e.Code) }

// Refused says the receiver will not take it until somebody changes something.
func (e *StatusError) Refused() bool {
	return e.Code == http.StatusUnauthorized || e.Code == http.StatusNotFound ||
		e.Code == http.StatusConflict || e.Code == http.StatusUnprocessableEntity
}

const webhookTimeout = 15 * time.Second

// Poster delivers to one destination.
type Poster struct {
	hook   Webhook
	client *http.Client
}

// NewPoster returns the delivery of a destination.
func NewPoster(h Webhook) (*Poster, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if h.CAFile != "" {
		pem, err := os.ReadFile(h.CAFile)
		if err != nil {
			return nil, fmt.Errorf("desk.webhooks %s: ca_file: %w", h.Name, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("desk.webhooks " + h.Name + ": ca_file holds no certificate")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &Poster{hook: h, client: &http.Client{
		Transport: transport, Timeout: webhookTimeout,
		// A redirect would carry the proof elsewhere: it is an answer like another.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Hook is the destination.
func (p *Poster) Hook() *Webhook { return &p.hook }

// Post sends a JSON body once; key is the same for every attempt. Its error quotes neither
// the address nor the secret.
func (p *Poster) Post(ctx context.Context, key string, body []byte) error {
	secret, err := p.hook.Secret.Resolve()
	if err != nil || secret == "" {
		return errors.New("webhook: the secret cannot be read")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.hook.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("webhook: the request cannot be made")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "trica-desk")
	req.Header.Set("Idempotency-Key", key)
	header, value := p.hook.Header, ""
	switch p.hook.Auth {
	case AuthHMAC:
		if header == "" {
			header = "X-Signature-256"
		}
		value = "sha256=" + Sign(secret, body)
	default:
		if header == "" {
			header = "Authorization"
		}
		value = "Bearer " + secret
	}
	req.Header.Set(header, value)
	res, err := p.client.Do(req)
	if err != nil {
		return errors.New("webhook: the receiver was not reached")
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &StatusError{Code: res.StatusCode}
	}
	return nil
}

// Sign is the HMAC-SHA256 of a body, in hexadecimal.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}
