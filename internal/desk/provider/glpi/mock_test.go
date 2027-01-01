package glpi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a settable time for the mock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

const testAdmin = "admin-token-for-tests"

type mockAPI struct {
	t       *testing.T
	m       *Mock
	srv     *httptest.Server
	session string
	clock   *clock
}

func newMockAPI(t *testing.T) *mockAPI {
	t.Helper()
	c := &clock{now: time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)}
	m := NewMock(MockOptions{AppToken: "app", UserToken: "user", AdminToken: testAdmin, Now: c.Now})
	srv := httptest.NewServer(m)
	t.Cleanup(func() { m.Close(); srv.Close() })
	a := &mockAPI{t: t, m: m, srv: srv, clock: c}
	var s struct {
		Session string `json:"session_token"`
	}
	if code := a.do(http.MethodGet, "/apirest.php/initSession", nil, "", &s, http.Header{"Authorization": {"user_token user"}}); code != 200 {
		t.Fatalf("initSession: %d", code)
	}
	a.session = s.Session
	return a
}

// do sends a request with the application token and the session, and decodes
// the answer into out when it is not nil.
func (a *mockAPI) do(method, path string, body io.Reader, contentType string, out any, extra http.Header) int {
	a.t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+path, body)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("App-Token", "app")
	if a.session != "" {
		req.Header.Set("Session-Token", a.session)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range extra {
		req.Header[k] = v
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil && len(raw) > 0 && res.StatusCode < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: %d %s: %v", method, path, res.StatusCode, raw, err)
		}
	}
	return res.StatusCode
}

func (a *mockAPI) post(path string, v any, out any) int {
	a.t.Helper()
	b, _ := json.Marshal(v)
	return a.do(http.MethodPost, path, bytes.NewReader(b), "application/json", out, nil)
}

func (a *mockAPI) admin(method, path string, v any, out any) int {
	a.t.Helper()
	var body io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		body = bytes.NewReader(b)
	}
	return a.do(method, "/__admin/"+path, body, "application/json", out, http.Header{"X-Mock-Admin-Token": {testAdmin}})
}

func (a *mockAPI) create(title string) int {
	a.t.Helper()
	var c struct {
		ID int `json:"id"`
	}
	if code := a.post("/apirest.php/Ticket", map[string]any{"input": map[string]any{"name": title, "content": "c"}}, &c); code != 201 {
		a.t.Fatalf("create: %d", code)
	}
	return c.ID
}

func (a *mockAPI) search(q url.Values) (int, []map[string]any) {
	a.t.Helper()
	var out struct {
		Data []map[string]any `json:"data"`
	}
	code := a.do(http.MethodGet, "/apirest.php/search/Ticket?"+q.Encode(), nil, "", &out, nil)
	return code, out.Data
}

func TestMockFollowups(t *testing.T) {
	a := newMockAPI(t)
	id := a.create("[DSK-1/1] laptop")
	a.clock.add(time.Minute)
	var added struct {
		ID int `json:"id"`
	}
	if code := a.post("/apirest.php/ITILFollowup", map[string]any{"input": map[string]any{"itemtype": "Ticket", "items_id": id, "content": "ordered", "is_private": 0}}, &added); code != 201 || added.ID == 0 {
		t.Fatalf("add follow-up: %d %+v", code, added)
	}
	a.clock.add(time.Minute)
	if code := a.admin(http.MethodPost, fmt.Sprintf("tickets/%d/followups", id), map[string]any{"content": "shipped", "private": true}, nil); code != 201 {
		t.Fatalf("admin follow-up: %d", code)
	}
	var list []map[string]any
	if code := a.do(http.MethodGet, fmt.Sprintf("/apirest.php/Ticket/%d/ITILFollowup", id), nil, "", &list, nil); code != 200 || len(list) != 2 {
		t.Fatalf("list: %d %v", code, list)
	}
	if list[0]["content"] != "ordered" || list[0]["users_id"] != float64(MockUserAPI) || list[0]["is_private"] != float64(0) ||
		list[1]["users_id"] != float64(MockUserTechnician) || list[1]["is_private"] != float64(1) || list[1]["date"] != "2027-01-02 10:02:00" {
		t.Fatalf("follow-ups %v", list)
	}
	var ticket map[string]any
	a.do(http.MethodGet, fmt.Sprintf("/apirest.php/Ticket/%d", id), nil, "", &ticket, nil)
	if ticket["date_mod"] != "2027-01-02 10:02:00" || ticket["date"] != "2027-01-02 10:00:00" {
		t.Fatalf("a follow-up moves the modification date: %v", ticket)
	}
	for _, in := range []map[string]any{
		{"itemtype": "Ticket", "items_id": 999, "content": "x"},
		{"itemtype": "Change", "items_id": id, "content": "x"},
		{"itemtype": "Ticket", "items_id": id, "content": ""},
	} {
		if code := a.post("/apirest.php/ITILFollowup", map[string]any{"input": in}, nil); code != 400 {
			t.Errorf("%v: %d", in, code)
		}
	}
	if code := a.do(http.MethodGet, "/apirest.php/Ticket/999/ITILFollowup", nil, "", nil, nil); code != 404 {
		t.Fatalf("unknown ticket: %d", code)
	}
}

func upload(t *testing.T, ticket int, name string, data []byte, manifestName string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	manifest, _ := json.Marshal(map[string]any{"input": map[string]any{"name": "Quote", "_filename": []string{manifestName}, "itemtype": "Ticket", "items_id": ticket}})
	_ = w.WriteField("uploadManifest", string(manifest))
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="filename[0]"; filename=%q`, name))
	h.Set("Content-Type", "application/pdf")
	part, _ := w.CreatePart(h)
	_, _ = part.Write(data)
	_ = w.Close()
	return &buf, w.FormDataContentType()
}

func TestMockDocuments(t *testing.T) {
	a := newMockAPI(t)
	id := a.create("[DSK-2/1] quote")
	data := []byte("%PDF-1.4 a quote")
	body, ct := upload(t, id, "quote.pdf", data, "quote.pdf")
	var added struct {
		ID int `json:"id"`
	}
	if code := a.do(http.MethodPost, "/apirest.php/Document", body, ct, &added, nil); code != 201 || added.ID == 0 {
		t.Fatalf("upload: %d", code)
	}
	var links []map[string]any
	if code := a.do(http.MethodGet, fmt.Sprintf("/apirest.php/Ticket/%d/Document_Item", id), nil, "", &links, nil); code != 200 || len(links) != 1 || links[0]["documents_id"] != float64(added.ID) {
		t.Fatalf("links: %d %v", code, links)
	}
	var tickets []adminTicketView
	a.admin(http.MethodGet, "tickets", nil, &tickets)
	sum := sha256.Sum256(data)
	if d := tickets[0].Documents; len(d) != 1 || d[0].SHA256 != hex.EncodeToString(sum[:]) || d[0].Size != len(data) || d[0].Name != "Quote" || d[0].MIME != "application/pdf" {
		t.Fatalf("documents %+v", d)
	}
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/__admin/tickets/%d/documents/%d", a.srv.URL, id, added.ID), nil)
	req.Header.Set("X-Mock-Admin-Token", testAdmin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !bytes.Equal(got, data) || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("content %q", got)
	}
	if code := a.admin(http.MethodGet, fmt.Sprintf("tickets/%d/documents/999", id), nil, nil); code != 404 {
		t.Fatalf("unknown document: %d", code)
	}
	for name, tc := range map[string]struct {
		ticket   int
		manifest string
		data     []byte
	}{
		"unknown ticket":    {999, "quote.pdf", data},
		"manifest mismatch": {id, "other.pdf", data},
		"file over 10 MiB":  {id, "quote.pdf", bytes.Repeat([]byte("a"), MockMaxDocument+1)},
	} {
		body, ct := upload(t, tc.ticket, "quote.pdf", tc.data, tc.manifest)
		if code := a.do(http.MethodPost, "/apirest.php/Document", body, ct, nil, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := a.do(http.MethodPost, "/apirest.php/Document", strings.NewReader("{}"), "application/json", nil, nil); code != 400 {
		t.Fatalf("not multipart: %d", code)
	}
	if code := a.do(http.MethodGet, "/apirest.php/Ticket/999/Document_Item", nil, "", nil, nil); code != 404 {
		t.Fatalf("unknown ticket: %d", code)
	}
}

func TestMockDocumentsAreBounded(t *testing.T) {
	a := newMockAPI(t)
	id := a.create("big")
	a.m.mu.Lock()
	a.m.docBytes = MockMaxDocuments - 10
	a.m.mu.Unlock()
	body, ct := upload(t, id, "a.pdf", bytes.Repeat([]byte("a"), 11), "a.pdf")
	if code := a.do(http.MethodPost, "/apirest.php/Document", body, ct, nil, nil); code != 400 {
		t.Fatalf("over the total: %d", code)
	}
}

func TestMockSearchByStatusAndDate(t *testing.T) {
	a := newMockAPI(t)
	first := a.create("[DSK-3/1] a")
	a.clock.add(time.Hour)
	second := a.create("[DSK-4/1] b")
	a.clock.add(time.Hour)
	if code := a.admin(http.MethodPost, fmt.Sprintf("tickets/%d/status", first), map[string]any{"status": 5}, nil); code != 200 {
		t.Fatalf("status: %d", code)
	}
	q := url.Values{
		"criteria[0][field]": {"19"}, "criteria[0][searchtype]": {"morethan"}, "criteria[0][value]": {"2027-01-02 11:30:00"},
		"forcedisplay[0]": {"12"}, "sort": {"19"}, "order": {"ASC"}, "range": {"0-49"},
	}
	code, rows := a.search(q)
	if code != 200 || len(rows) != 1 || rows[0]["2"] != float64(first) || rows[0]["12"] != float64(5) || rows[0]["19"] != "2027-01-02 12:00:00" {
		t.Fatalf("modified since: %d %v", code, rows)
	}
	q = url.Values{
		"criteria[0][field]": {"12"}, "criteria[0][searchtype]": {"equals"}, "criteria[0][value]": {"1"},
		"criteria[1][link]": {"AND"}, "criteria[1][field]": {"19"}, "criteria[1][searchtype]": {"lessthan"}, "criteria[1][value]": {"2027-01-02 11:30:00"},
		"range": {"0-49"},
	}
	if code, rows := a.search(q); code != 200 || len(rows) != 1 || rows[0]["2"] != float64(second) {
		t.Fatalf("status and before: %d %v", code, rows)
	}
	q = url.Values{"criteria[0][field]": {"2"}, "criteria[0][searchtype]": {"equals"}, "criteria[0][value]": {fmt.Sprint(second)}, "range": {"0-49"}}
	if code, rows := a.search(q); code != 200 || len(rows) != 1 {
		t.Fatalf("by number: %d %v", code, rows)
	}
	if code, rows := a.search(url.Values{"range": {"0-49"}, "sort": {"2"}, "order": {"DESC"}}); code != 200 || len(rows) != 2 || rows[0]["2"] != float64(second) {
		t.Fatalf("every ticket, by number descending: %d %v", code, rows)
	}
	for name, q := range map[string]url.Values{
		"OR":            {"criteria[0][field]": {"1"}, "criteria[0][searchtype]": {"contains"}, "criteria[0][value]": {"a"}, "criteria[1][link]": {"OR"}, "criteria[1][field]": {"1"}, "range": {"0-1"}},
		"unknown field": {"criteria[0][field]": {"80"}, "criteria[0][searchtype]": {"equals"}, "range": {"0-1"}},
		"bad date":      {"criteria[0][field]": {"19"}, "criteria[0][searchtype]": {"morethan"}, "criteria[0][value]": {"yesterday"}, "range": {"0-1"}},
		"unknown sort":  {"sort": {"80"}, "range": {"0-1"}},
	} {
		if code, _ := a.search(q); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestMockAdminPlane(t *testing.T) {
	a := newMockAPI(t)
	id := a.create("[DSK-5/1] x")
	// No token, a wrong one, or no admin plane at all: 404.
	for _, token := range []string{"", "wrong"} {
		if code := a.do(http.MethodGet, "/__admin/tickets", nil, "", nil, http.Header{"X-Mock-Admin-Token": {token}}); code != 404 {
			t.Fatalf("token %q: %d", token, code)
		}
	}
	closed := httptest.NewServer(NewMock(MockOptions{}))
	defer closed.Close()
	res, err := http.Get(closed.URL + "/__admin/tickets")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("no admin token: %d", res.StatusCode)
	}
	for name, tc := range map[string]struct {
		method, path string
		body         any
		want         int
	}{
		"status of an unknown ticket":    {http.MethodPost, "tickets/999/status", map[string]any{"status": 2}, 404},
		"status without a number":        {http.MethodPost, fmt.Sprintf("tickets/%d/status", id), map[string]any{"state": 2}, 400},
		"follow-up of an unknown ticket": {http.MethodPost, "tickets/999/followups", map[string]any{"content": "x"}, 404},
		"empty follow-up":                {http.MethodPost, fmt.Sprintf("tickets/%d/followups", id), map[string]any{"content": ""}, 400},
		"not a number":                   {http.MethodPost, "tickets/x/status", map[string]any{"status": 2}, 404},
		"unknown route":                  {http.MethodGet, "nothing", nil, 404},
		"unknown ticket route":           {http.MethodPost, fmt.Sprintf("tickets/%d/other", id), nil, 404},
		"unknown op":                     {http.MethodPost, "faults", map[string]any{"op": "delete", "status": 500}, 400},
		"status out of range":            {http.MethodPost, "faults", map[string]any{"op": "get", "status": 200}, 400},
		"nothing to do":                  {http.MethodPost, "faults", map[string]any{}, 400},
		"op without a fault":             {http.MethodPost, "faults", map[string]any{"op": "get"}, 400},
		"unknown key":                    {http.MethodPost, "faults", map[string]any{"op": "get", "status": 500, "extra": 1}, 400},
	} {
		if code := a.admin(tc.method, tc.path, tc.body, nil); code != tc.want {
			t.Errorf("%s: %d, want %d", name, code, tc.want)
		}
	}
	// Faults: a forced status, a body, a delay, then cleared.
	if code := a.admin(http.MethodPost, "faults", map[string]any{"op": "get", "status": 503, "count": 1}, nil); code != 200 {
		t.Fatalf("fault: %d", code)
	}
	path := fmt.Sprintf("/apirest.php/Ticket/%d", id)
	if code := a.do(http.MethodGet, path, nil, "", nil, nil); code != 503 {
		t.Fatalf("forced: %d", code)
	}
	if code := a.do(http.MethodGet, path, nil, "", nil, nil); code != 200 {
		t.Fatalf("once only: %d", code)
	}
	a.admin(http.MethodPost, "faults", map[string]any{"op": "get", "body": "<html>", "delay_ms": 1}, nil)
	a.admin(http.MethodPost, "faults", map[string]any{"op": "get", "clear": true}, nil)
	var ticket map[string]any
	if code := a.do(http.MethodGet, path, nil, "", &ticket, nil); code != 200 || ticket["id"] != float64(id) {
		t.Fatalf("cleared: %d %v", code, ticket)
	}
	a.admin(http.MethodPost, "faults", map[string]any{"page_limit": 1, "lose": 1, "expire_sessions": true}, nil)
	if code := a.do(http.MethodGet, path, nil, "", nil, nil); code != 401 {
		t.Fatalf("sessions expired: %d", code)
	}
	var requests []FakeRequest
	if a.admin(http.MethodGet, "requests", nil, &requests); len(requests) == 0 || requests[0].Op != opInit {
		t.Fatalf("requests %v", requests)
	}
	if code := a.admin(http.MethodPost, "reset", nil, nil); code != 200 {
		t.Fatalf("reset: %d", code)
	}
	var tickets []adminTicketView
	if a.admin(http.MethodGet, "tickets", nil, &tickets); len(tickets) != 0 {
		t.Fatalf("after reset: %v", tickets)
	}
}

func TestMockProbeAndLimits(t *testing.T) {
	m := NewMock(MockOptions{})
	srv := httptest.NewServer(m)
	defer srv.Close()
	m.Close()
	m.Close() // twice is fine
	res, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("probe: %d", res.StatusCode)
	}
	for range mockMaxRequests + 5 {
		r, err := http.Get(srv.URL + "/apirest.php/nothing")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	if n := len(m.Requests()); n != mockMaxRequests {
		t.Fatalf("kept %d requests", n)
	}
	for _, p := range []string{"/apirest.php/Ticket/x", "/apirest.php/Ticket/1/Other", "/other"} {
		r, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
}
