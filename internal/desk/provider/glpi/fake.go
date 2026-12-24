package glpi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/graalsystems/trica/internal/collect"
)

// What the fake accepts.
const (
	FakeAppToken  = "fake-app-token-0000~not-real"  //nolint:gosec // G101: the fixed token of an in-process fake, not a credential
	FakeUserToken = "fake-user-token-0000~not-real" //nolint:gosec // G101: the fixed token of an in-process fake
)

// FakeTicket is a ticket the fake holds.
type FakeTicket struct {
	ID       int
	Title    string
	Content  string
	Category int
	Entity   int
	// Status is written as is in the answers: a number, or anything else.
	Status any
}

// FakeRequest is one request the fake received. No token is kept.
type FakeRequest struct {
	Op     string
	Method string
	Path   string
	Query  string
	// TokenInURL: a token was in the URL: always a bug.
	TokenInURL bool
}

// FakeGLPI is an in-process legacy REST API over TLS (use Client for a client
// that trusts it). Its knobs may be turned at any time, from any goroutine.
// The operations they name are initSession, search, create, get, killSession.
type FakeGLPI struct {
	server *httptest.Server
	dir    string
	done   chan struct{} // closed by Close: releases the delayed requests

	mu        sync.Mutex
	sessions  map[string]bool
	opened    int
	tickets   []FakeTicket
	nextID    int
	requests  []FakeRequest
	pageLimit int
	status    map[string]forced
	body      map[string]string
	delay     map[string]time.Duration
	lose      int
}

type forced struct {
	code int
	left int // <0: for ever
}

// NewFake starts an empty instance.
func NewFake() (*FakeGLPI, error) {
	dir, err := os.MkdirTemp("", "glpi-fake-")
	if err != nil {
		return nil, err
	}
	for name, v := range map[string]string{"app-token": FakeAppToken, "user-token": FakeUserToken} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	f := &FakeGLPI{dir: dir, done: make(chan struct{}), nextID: 1, sessions: map[string]bool{}, status: map[string]forced{}, body: map[string]string{}, delay: map[string]time.Duration{}}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	return f, nil
}

// Close stops the server and removes the token files.
func (f *FakeGLPI) Close() {
	close(f.done)
	f.server.Close()
	_ = os.RemoveAll(f.dir)
}

// Config is a configuration aimed at the fake.
func (f *FakeGLPI) Config() Config {
	return Config{
		BaseURL:    f.server.URL + "/apirest.php",
		AppToken:   collect.Secret("file:" + filepath.Join(f.dir, "app-token")),
		UserToken:  collect.Secret("file:" + filepath.Join(f.dir, "user-token")),
		HTTPClient: f.server.Client(),
		Timeout:    10 * time.Second,
	}
}

// ExpireSessions forgets every open session.
func (f *FakeGLPI) ExpireSessions() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.sessions)
}

// Sessions returns how many sessions are open and how many were opened.
func (f *FakeGLPI) Sessions() (open, opened int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions), f.opened
}

// Status makes the next n answers of op the given status (n < 0: all of them;
// 0: none). Nothing of the operation is executed.
func (f *FakeGLPI) Status(op string, code, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[op] = forced{code: code, left: n}
}

// Body forces the body of the successful answers of op; "" restores them. The
// operation is executed.
func (f *FakeGLPI) Body(op, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body[op] = body
}

// Delay makes op wait before it is executed; 0 restores it.
func (f *FakeGLPI) Delay(op string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delay[op] = d
}

// LoseCreateAnswers makes the next n creations succeed and then cut the
// connection without an answer.
func (f *FakeGLPI) LoseCreateAnswers(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lose = n
}

// PageLimit caps the results of one search answer, below what was asked.
func (f *FakeGLPI) PageLimit(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pageLimit = n
}

// AddTicket puts a ticket in and returns its number. Status defaults to 1.
func (f *FakeGLPI) AddTicket(t FakeTicket) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.add(t)
}

func (f *FakeGLPI) add(t FakeTicket) int {
	t.ID = f.nextID
	f.nextID++
	if t.Status == nil {
		t.Status = 1
	}
	f.tickets = append(f.tickets, t)
	return t.ID
}

// SetStatus sets the status of a ticket, known or not.
func (f *FakeGLPI) SetStatus(id int, status any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.tickets {
		if f.tickets[i].ID == id {
			f.tickets[i].Status = status
		}
	}
}

// Tickets returns the tickets held.
func (f *FakeGLPI) Tickets() []FakeTicket {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tickets)
}

// Requests returns what the fake received, in order.
func (f *FakeGLPI) Requests() []FakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func operation(r *http.Request) (op string, id int) {
	p, ok := strings.CutPrefix(r.URL.Path, "/apirest.php/")
	switch {
	case !ok:
	case r.Method == http.MethodGet && p == "initSession":
		return opInit, 0
	case r.Method == http.MethodGet && p == "killSession":
		return opKill, 0
	case r.Method == http.MethodGet && p == "search/Ticket":
		return opSearch, 0
	case r.Method == http.MethodPost && p == "Ticket":
		return opCreate, 0
	case r.Method == http.MethodGet && strings.HasPrefix(p, "Ticket/"):
		n, err := strconv.Atoi(strings.TrimPrefix(p, "Ticket/"))
		if err == nil {
			return opGet, n
		}
	}
	return "", 0
}

func (f *FakeGLPI) handle(w http.ResponseWriter, r *http.Request) {
	op, id := operation(r)
	f.mu.Lock()
	delay := f.delay[op]
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		case <-f.done:
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	inURL := r.URL.String()
	f.requests = append(f.requests, FakeRequest{
		Op: op, Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
		TokenInURL: strings.Contains(inURL, FakeAppToken) || strings.Contains(inURL, FakeUserToken) || strings.Contains(inURL, "fake-session-"),
	})
	if op == "" {
		refuse(w, http.StatusBadRequest, "ERROR_RESOURCE_NOT_FOUND_NOR_COMMONDBTM")
		return
	}
	if s := f.status[op]; s.left != 0 {
		if s.left > 0 {
			s.left--
			f.status[op] = s
		}
		refuse(w, s.code, "ERROR_FORCED")
		return
	}
	if r.Header.Get("App-Token") != FakeAppToken {
		refuse(w, http.StatusBadRequest, "ERROR_WRONG_APP_TOKEN_PARAMETER")
		return
	}
	session := r.Header.Get("Session-Token")
	if op == opInit {
		if r.Header.Get("Authorization") != "user_token "+FakeUserToken {
			refuse(w, http.StatusUnauthorized, "ERROR_GLPI_LOGIN_USER_TOKEN")
			return
		}
		f.opened++
		s := "fake-session-" + strconv.Itoa(f.opened)
		f.sessions[s] = true
		f.answer(w, op, http.StatusOK, map[string]any{"session_token": s})
		return
	}
	if !f.sessions[session] {
		refuse(w, http.StatusUnauthorized, "ERROR_SESSION_TOKEN_INVALID")
		return
	}
	switch op {
	case opKill:
		delete(f.sessions, session)
		f.answer(w, op, http.StatusOK, true)
	case opSearch:
		f.search(w, r)
	case opCreate:
		f.create(w, r)
	case opGet:
		for _, t := range f.tickets {
			if t.ID == id {
				f.answer(w, op, http.StatusOK, map[string]any{"id": t.ID, "name": t.Title, "content": t.Content, "status": t.Status, "entities_id": t.Entity})
				return
			}
		}
		refuse(w, http.StatusNotFound, "ERROR_ITEM_NOT_FOUND")
	}
}

func (f *FakeGLPI) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Input struct {
			Name     string `json:"name"`
			Content  string `json:"content"`
			Category int    `json:"itilcategories_id"`
			Entity   int    `json:"entities_id"`
		} `json:"input"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Input.Name == "" {
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
	id := f.add(FakeTicket{Title: in.Input.Name, Content: in.Input.Content, Category: in.Input.Category, Entity: in.Input.Entity})
	if f.lose > 0 {
		f.lose--
		// The ticket is in; the client never hears of it.
		panic(http.ErrAbortHandler)
	}
	f.answer(w, opCreate, http.StatusCreated, map[string]any{"id": id, "message": ""})
}

func (f *FakeGLPI) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("criteria[0][field]") != fieldTitle || q.Get("criteria[0][searchtype]") != "contains" {
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
	value := strings.ToLower(q.Get("criteria[0][value]"))
	var found []FakeTicket
	for _, t := range f.tickets {
		if strings.Contains(strings.ToLower(t.Title), value) {
			found = append(found, t)
		}
	}
	// Newest first: the client must not count on the order.
	slices.Reverse(found)
	from, to := 0, 0
	if _, err := fmt.Sscanf(q.Get("range"), "%d-%d", &from, &to); err != nil || from < 0 || to < from {
		refuse(w, http.StatusBadRequest, "ERROR_RANGE_EXCEED_TOTAL")
		return
	}
	total := len(found)
	if from > 0 && from >= total {
		refuse(w, http.StatusBadRequest, "ERROR_RANGE_EXCEED_TOTAL")
		return
	}
	end := min(to+1, total)
	if f.pageLimit > 0 {
		end = min(end, from+f.pageLimit)
	}
	out := map[string]any{"totalcount": total, "count": end - from}
	status := http.StatusOK
	if total > 0 {
		data := []map[string]any{}
		for _, t := range found[from:end] {
			data = append(data, map[string]any{fieldTitle: t.Title, fieldID: t.ID})
		}
		out["data"] = data
		w.Header().Set("Content-Range", fmt.Sprintf("%d-%d/%d", from, end-1, total))
		if end-from < total {
			status = http.StatusPartialContent
		}
	}
	f.answer(w, opSearch, status, out)
}

func (f *FakeGLPI) answer(w http.ResponseWriter, op string, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if b := f.body[op]; b != "" {
		_, _ = w.Write([]byte(b))
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, apiCode string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode([]string{apiCode, "SECRET-BODY-MARKER a message that may quote the request"})
}
