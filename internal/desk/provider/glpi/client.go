package glpi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/graalsystems/trica/internal/collect"
)

const (
	// DefaultTimeout bounds one request when Config.Timeout is zero.
	DefaultTimeout = 30 * time.Second
	// maxBody bounds one answer.
	maxBody = 4 << 20
)

// Operations, as they appear in errors and logs.
const (
	opInit   = "initSession"
	opKill   = "killSession"
	opSearch = "search"
	opCreate = "create"
	opGet    = "get"
)

// Config describes one instance.
type Config struct {
	// BaseURL is the root of the legacy REST API, over https, such as
	// https://helpdesk.example.com/apirest.php.
	BaseURL string
	// AppToken is the reference (file: or env:) of the application token of
	// the API client declared on the instance.
	AppToken collect.Secret
	// UserToken is the reference of the API token of the account that opens
	// the tickets. It should have the fewest rights that let it create a
	// ticket and read back its own.
	UserToken collect.Secret
	// Category is the ITIL category of the tickets; 0 sets none.
	Category int
	// Entity is the entity of the tickets. Nil leaves it to the account's
	// default; 0 is the root entity.
	Entity *int
	// Timeout bounds one request; 0 means DefaultTimeout.
	Timeout time.Duration
	// HTTPClient carries the TLS settings; nil uses the default transport.
	// Redirects are refused whatever it says: the tokens must not follow one.
	HTTPClient *http.Client
	// Logger receives identifiers and sizes; nil discards.
	Logger *slog.Logger
}

// Client talks to one instance. It opens a session on first use, reopens it
// once when the instance says it has expired, and is safe for concurrent use.
type Client struct {
	base      *url.URL
	hc        *http.Client
	log       *slog.Logger
	appToken  collect.Secret
	userToken collect.Secret
	category  int
	entity    *int
	timeout   time.Duration

	// creating serialises CreateTicket: two concurrent calls with the same
	// reference would both find nothing and both create.
	creating chan struct{}

	mu      sync.Mutex
	session string
	app     string // the application token of the open session
}

// New checks cfg. It makes no request and reads no secret.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("glpi: base URL must be an https URL without user, query or fragment")
	}
	if cfg.AppToken == "" || cfg.UserToken == "" {
		return nil, errors.New("glpi: the application token and the user token references are required")
	}
	if cfg.Category < 0 || (cfg.Entity != nil && *cfg.Entity < 0) {
		return nil, errors.New("glpi: category and entity cannot be negative")
	}
	c := &Client{
		base: u, log: cfg.Logger, appToken: cfg.AppToken, userToken: cfg.UserToken,
		category: cfg.Category, timeout: cfg.Timeout, creating: make(chan struct{}, 1),
	}
	if cfg.Entity != nil {
		e := *cfg.Entity
		c.entity = &e
	}
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	hc := http.Client{}
	if cfg.HTTPClient != nil {
		hc = *cfg.HTTPClient
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.hc = &hc
	return c, nil
}

// Close ends the session, if one is open. The client stays usable: the next
// call opens a new one.
func (c *Client) Close(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == "" {
		return nil
	}
	session, app := c.session, c.app
	c.session, c.app = "", ""
	status, _, body, err := c.send(ctx, opKill, http.MethodGet, "killSession", nil, nil,
		http.Header{"App-Token": {app}, "Session-Token": {session}}, app, session)
	if err != nil {
		return err
	}
	// A session the instance no longer knows is a closed session.
	if status == http.StatusOK || status == http.StatusUnauthorized {
		return nil
	}
	return answerError(opKill, status, body)
}

// open returns the current session, opening one if there is none or if the
// current one is stale (the one a request was just refused with).
func (c *Client) open(ctx context.Context, stale string) (session, app string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != "" && c.session != stale {
		return c.session, c.app, nil
	}
	c.session, c.app = "", ""
	// Read at every opening, so that a rotated token is picked up.
	app, err = c.appToken.Resolve()
	if err != nil {
		return "", "", fmt.Errorf("glpi: application token: %w", err)
	}
	user, err := c.userToken.Resolve()
	if err != nil {
		return "", "", fmt.Errorf("glpi: user token: %w", err)
	}
	if app == "" || user == "" {
		return "", "", errors.New("glpi: empty token file")
	}
	status, _, body, err := c.send(ctx, opInit, http.MethodGet, "initSession", nil, nil,
		http.Header{"App-Token": {app}, "Authorization": {"user_token " + user}}, app, user)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusOK {
		return "", "", answerError(opInit, status, body)
	}
	var out struct {
		SessionToken string `json:"session_token"`
	}
	if json.Unmarshal(body, &out) != nil || out.SessionToken == "" {
		return "", "", &Error{Op: opInit, Status: status, kind: ErrUnreadable}
	}
	c.session, c.app = out.SessionToken, app
	c.log.DebugContext(ctx, "glpi session opened")
	return c.session, c.app, nil
}

// call performs a request in the session. A 401 means the request was not
// executed: the session is reopened and the request sent again, once.
func (c *Client) call(ctx context.Context, op, method, path string, q url.Values, payload []byte) (int, http.Header, []byte, error) {
	stale := ""
	for attempt := 1; ; attempt++ {
		session, app, err := c.open(ctx, stale)
		if err != nil {
			return 0, nil, nil, err
		}
		status, header, body, err := c.send(ctx, op, method, path, q, payload,
			http.Header{"App-Token": {app}, "Session-Token": {session}}, app, session)
		if err != nil {
			return 0, nil, nil, err
		}
		if status != http.StatusUnauthorized || attempt > 1 {
			return status, header, body, nil
		}
		c.log.InfoContext(ctx, "glpi session refused, opening a new one", "op", op)
		stale = session
	}
}

// send is the only place that touches the network.
func (c *Client) send(ctx context.Context, op, method, path string, q url.Values, payload []byte, header http.Header, secrets ...string) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	u := c.base.JoinPath(path)
	u.RawQuery = q.Encode()
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	fail := func(status int, err error) (int, http.Header, []byte, error) {
		return 0, nil, nil, &Error{Op: op, Status: status, kind: ErrUnreachable, cause: scrub(err, secrets...)}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return fail(0, err)
	}
	req.Header = header
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fail(0, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return fail(resp.StatusCode, err)
	}
	if len(body) > maxBody {
		return 0, nil, nil, &Error{Op: op, Status: resp.StatusCode, kind: ErrUnreadable, cause: errors.New("answer too large")}
	}
	return resp.StatusCode, resp.Header, body, nil
}

// answerError builds the error of an answer that is not a success. The API
// answers ["ERROR_CODE", "message"]; only the code is kept.
func answerError(op string, status int, body []byte) *Error {
	e := &Error{Op: op, Status: status, kind: statusKind(status)}
	var parts []any
	if json.Unmarshal(body, &parts) == nil && len(parts) > 0 {
		if code, ok := parts[0].(string); ok && apiCode.MatchString(code) {
			e.Code = code
		}
	}
	return e
}

// number reads an integer the API may write as a number or as a string.
func number(raw json.RawMessage) (int, bool) {
	n, err := strconv.Atoi(strings.Trim(string(raw), `"`))
	return n, err == nil
}
