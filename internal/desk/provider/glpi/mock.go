package glpi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The operations the mock serves beyond those of the client (client.go).
const (
	opFollowups   = "followups"   // GET Ticket/{id}/ITILFollowup
	opAddFollowup = "addFollowup" // POST ITILFollowup
	opAddDocument = "addDocument" // POST Document (multipart)
	opDocuments   = "documents"   // GET Ticket/{id}/Document_Item
)

// Search field numbers of the Ticket item type the mock knows, with those of
// ticket.go (1 title, 2 number).
const (
	fieldStatus   = "12"
	fieldModified = "19"
)

// Limits of the mock: it holds everything in memory.
const (
	// MockMaxDocument is the largest file one upload may carry.
	MockMaxDocument = 10 << 20
	// MockMaxDocuments is what all the documents held may weigh together.
	MockMaxDocuments = 200 << 20
	// mockMaxRequests is how many requests are kept for Requests, the oldest
	// dropped first.
	mockMaxRequests = 1000
)

// MockUserAPI is the user number of what the API account writes; a person of
// the provider, on the admin plane, writes as MockUserTechnician.
const (
	MockUserAPI        = 2
	MockUserTechnician = 7
)

// glpiTime is the way the legacy API writes a date.
const glpiTime = "2006-01-02 15:04:05"

// FakeTicket is a ticket the mock holds.
type FakeTicket struct {
	ID       int
	Title    string
	Content  string
	Category int
	Entity   int
	// Status is written as is in the answers: a number, or anything else.
	Status any
	// Opened and Modified are set by the mock when zero.
	Opened, Modified time.Time
	Followups        []FakeFollowup
	Documents        []FakeDocument
}

// FakeFollowup is a follow-up of a ticket.
type FakeFollowup struct {
	ID      int
	Content string
	Private bool
	// UserID is MockUserAPI for what the API account wrote.
	UserID int
	Date   time.Time
}

// FakeDocument is a document linked to a ticket. Its content is kept, and read
// back on the admin plane only.
type FakeDocument struct {
	ID       int
	Name     string
	Filename string
	MIME     string
	Size     int
	SHA256   string
	Date     time.Time
	data     []byte
}

// FakeRequest is one request the mock received. No token is kept.
type FakeRequest struct {
	Op     string
	Method string
	Path   string
	Query  string
	// TokenInURL: a token was in the URL: always a bug.
	TokenInURL bool
}

// MockOptions configures a Mock.
type MockOptions struct {
	// AppToken and UserToken are what the API accepts; empty: FakeAppToken
	// and FakeUserToken.
	AppToken, UserToken string
	// AdminToken opens the admin plane under /__admin/, given in the
	// X-Mock-Admin-Token header; empty: no admin plane (404).
	AdminToken string
	// Now is the clock; nil: time.Now.
	Now func() time.Time
}

// Mock is a double of the legacy REST API of GLPI, as an http.Handler. It is
// what FakeGLPI serves in process to the tests, and what `trica glpi-mock`
// serves to an installation that tries its hand-offs without a provider. It
// is synthesised (testdata/README.md) and holds everything in memory. Its
// knobs may be turned at any time, from any goroutine; the operations they
// name are those of the client (initSession, search, create, get,
// killSession) and followups, addFollowup, addDocument, documents.
type Mock struct {
	appToken, userToken, adminToken string
	now                             func() time.Time
	done                            chan struct{} // closed by Close: releases the delayed requests
	closeOnce                       sync.Once

	mu        sync.Mutex
	sessions  map[string]bool
	opened    int
	tickets   []FakeTicket
	nextID    int // tickets
	nextItem  int // follow-ups and documents
	docBytes  int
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

// NewMock returns an empty instance.
func NewMock(o MockOptions) *Mock {
	m := &Mock{
		appToken: o.AppToken, userToken: o.UserToken, adminToken: o.AdminToken, now: o.Now,
		done: make(chan struct{}),
	}
	if m.appToken == "" {
		m.appToken = FakeAppToken
	}
	if m.userToken == "" {
		m.userToken = FakeUserToken
	}
	if m.now == nil {
		m.now = time.Now
	}
	m.reset()
	return m
}

func (m *Mock) reset() {
	m.sessions, m.opened = map[string]bool{}, 0
	m.tickets, m.nextID, m.nextItem, m.docBytes = nil, 1, 1, 0
	m.requests, m.pageLimit, m.lose = nil, 0, 0
	m.status, m.body, m.delay = map[string]forced{}, map[string]string{}, map[string]time.Duration{}
}

// Close releases the requests that wait on a Delay. The handler keeps
// answering.
func (m *Mock) Close() { m.closeOnce.Do(func() { close(m.done) }) }

// ExpireSessions forgets every open session.
func (m *Mock) ExpireSessions() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.sessions)
}

// Sessions returns how many sessions are open and how many were opened.
func (m *Mock) Sessions() (open, opened int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions), m.opened
}

// Status makes the next n answers of op the given status (n < 0: all of them;
// 0: none). Nothing of the operation is executed.
func (m *Mock) Status(op string, code, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status[op] = forced{code: code, left: n}
}

// Body forces the body of the successful answers of op; "" restores them. The
// operation is executed.
func (m *Mock) Body(op, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.body[op] = body
}

// Delay makes op wait before it is executed; 0 restores it.
func (m *Mock) Delay(op string, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delay[op] = d
}

// LoseCreateAnswers makes the next n creations succeed and then cut the
// connection without an answer.
func (m *Mock) LoseCreateAnswers(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lose = n
}

// PageLimit caps the results of one search answer, below what was asked.
func (m *Mock) PageLimit(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pageLimit = n
}

// AddTicket puts a ticket in and returns its number. Status defaults to 1.
func (m *Mock) AddTicket(t FakeTicket) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.add(t)
}

func (m *Mock) add(t FakeTicket) int {
	t.ID = m.nextID
	m.nextID++
	if t.Status == nil {
		t.Status = 1
	}
	now := m.now().UTC().Truncate(time.Second)
	if t.Opened.IsZero() {
		t.Opened = now
	}
	if t.Modified.IsZero() {
		t.Modified = t.Opened
	}
	m.tickets = append(m.tickets, t)
	return t.ID
}

func (m *Mock) ticket(id int) *FakeTicket {
	for i := range m.tickets {
		if m.tickets[i].ID == id {
			return &m.tickets[i]
		}
	}
	return nil
}

// SetStatus sets the status of a ticket, known or not, as a person of the
// provider would: its modification date moves.
func (m *Mock) SetStatus(id int, status any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.ticket(id); t != nil {
		t.Status = status
		t.Modified = m.now().UTC().Truncate(time.Second)
	}
}

// AddFollowup adds a follow-up to a ticket as a person of the provider would,
// and returns its number; 0 when the ticket is unknown.
func (m *Mock) AddFollowup(id int, content string, private bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.followup(id, content, private, MockUserTechnician)
}

func (m *Mock) followup(id int, content string, private bool, user int) int {
	t := m.ticket(id)
	if t == nil {
		return 0
	}
	now := m.now().UTC().Truncate(time.Second)
	n := m.nextItem
	m.nextItem++
	t.Followups = append(t.Followups, FakeFollowup{ID: n, Content: content, Private: private, UserID: user, Date: now})
	t.Modified = now
	return n
}

// Tickets returns the tickets held, without the content of their documents.
func (m *Mock) Tickets() []FakeTicket {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.tickets)
	for i := range out {
		out[i].Followups = slices.Clone(out[i].Followups)
		out[i].Documents = slices.Clone(out[i].Documents)
		for j := range out[i].Documents {
			out[i].Documents[j].data = nil
		}
	}
	return out
}

// Requests returns what the mock received, in order (the latest 1000).
func (m *Mock) Requests() []FakeRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.requests)
}

func operation(r *http.Request) (op string, id int) {
	p, ok := strings.CutPrefix(r.URL.Path, "/apirest.php/")
	if !ok {
		return "", 0
	}
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	switch {
	case get && p == "initSession":
		return opInit, 0
	case get && p == "killSession":
		return opKill, 0
	case get && p == "search/Ticket":
		return opSearch, 0
	case post && p == "Ticket":
		return opCreate, 0
	case post && p == "ITILFollowup":
		return opAddFollowup, 0
	case post && p == "Document":
		return opAddDocument, 0
	case get && strings.HasPrefix(p, "Ticket/"):
		rest := strings.TrimPrefix(p, "Ticket/")
		num, sub, _ := strings.Cut(rest, "/")
		n, err := strconv.Atoi(num)
		if err != nil {
			return "", 0
		}
		switch sub {
		case "":
			return opGet, n
		case "ITILFollowup":
			return opFollowups, n
		case "Document_Item":
			return opDocuments, n
		}
	}
	return "", 0
}

// ServeHTTP serves the legacy API under /apirest.php/, the admin plane under
// /__admin/ and a probe at /healthz.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/healthz":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "ok\n")
		return
	case strings.HasPrefix(r.URL.Path, "/__admin/"):
		m.admin(w, r)
		return
	}
	op, id := operation(r)
	m.mu.Lock()
	delay := m.delay[op]
	m.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		case <-m.done:
			return
		}
	}
	// A document is read before the lock is taken: a slow upload must not stop the others.
	var upload *FakeDocument
	var linked int
	var uploadErr string
	if op == opAddDocument {
		upload, linked, uploadErr = readDocument(w, r)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	inURL := r.URL.String()
	m.requests = append(m.requests, FakeRequest{
		Op: op, Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
		TokenInURL: strings.Contains(inURL, m.appToken) || strings.Contains(inURL, m.userToken) || strings.Contains(inURL, "fake-session-"),
	})
	if len(m.requests) > mockMaxRequests {
		m.requests = slices.Delete(m.requests, 0, len(m.requests)-mockMaxRequests)
	}
	if op == "" {
		refuse(w, http.StatusBadRequest, "ERROR_RESOURCE_NOT_FOUND_NOR_COMMONDBTM")
		return
	}
	if s := m.status[op]; s.left != 0 {
		if s.left > 0 {
			s.left--
			m.status[op] = s
		}
		refuse(w, s.code, "ERROR_FORCED")
		return
	}
	if !same(r.Header.Get("App-Token"), m.appToken) {
		refuse(w, http.StatusBadRequest, "ERROR_WRONG_APP_TOKEN_PARAMETER")
		return
	}
	session := r.Header.Get("Session-Token")
	if op == opInit {
		if !same(r.Header.Get("Authorization"), "user_token "+m.userToken) {
			refuse(w, http.StatusUnauthorized, "ERROR_GLPI_LOGIN_USER_TOKEN")
			return
		}
		m.opened++
		s := "fake-session-" + strconv.Itoa(m.opened)
		m.sessions[s] = true
		m.answer(w, op, http.StatusOK, map[string]any{"session_token": s})
		return
	}
	if !m.sessions[session] {
		refuse(w, http.StatusUnauthorized, "ERROR_SESSION_TOKEN_INVALID")
		return
	}
	switch op {
	case opKill:
		delete(m.sessions, session)
		m.answer(w, op, http.StatusOK, true)
	case opSearch:
		m.search(w, r)
	case opCreate:
		m.create(w, r)
	case opGet:
		if t := m.ticket(id); t != nil {
			m.answer(w, op, http.StatusOK, map[string]any{
				"id": t.ID, "name": t.Title, "content": t.Content, "status": t.Status, "entities_id": t.Entity,
				"itilcategories_id": t.Category, "date": t.Opened.Format(glpiTime), "date_mod": t.Modified.Format(glpiTime),
			})
			return
		}
		refuse(w, http.StatusNotFound, "ERROR_ITEM_NOT_FOUND")
	case opFollowups:
		m.followups(w, id)
	case opAddFollowup:
		m.addFollowup(w, r)
	case opAddDocument:
		m.addDocument(w, upload, linked, uploadErr)
	case opDocuments:
		m.documents(w, id)
	}
}

func same(got, want string) bool { return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 }

func (m *Mock) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Input struct {
			Name     string `json:"name"`
			Content  string `json:"content"`
			Category int    `json:"itilcategories_id"`
			Entity   int    `json:"entities_id"`
		} `json:"input"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil || in.Input.Name == "" {
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
	id := m.add(FakeTicket{Title: in.Input.Name, Content: in.Input.Content, Category: in.Input.Category, Entity: in.Input.Entity})
	if m.lose > 0 {
		m.lose--
		// The ticket is in; the client never hears of it.
		panic(http.ErrAbortHandler)
	}
	m.answer(w, opCreate, http.StatusCreated, map[string]any{"id": id, "message": ""})
}

type criterion struct{ field, searchtype, value, link string }

// criteria reads criteria[i][…] in order; the mock knows AND only.
func criteria(q map[string][]string) ([]criterion, bool) {
	var out []criterion
	for i := 0; ; i++ {
		k := func(s string) string { return fmt.Sprintf("criteria[%d][%s]", i, s) }
		if _, ok := q[k("field")]; !ok {
			return out, true
		}
		c := criterion{field: first(q[k("field")]), searchtype: first(q[k("searchtype")]), value: first(q[k("value")]), link: first(q[k("link")])}
		if c.link != "" && !strings.EqualFold(c.link, "AND") {
			return nil, false
		}
		out = append(out, c)
	}
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// matches tells whether a ticket passes a criterion; ok is false for a field
// or a search type the mock does not know.
func (c criterion) matches(t FakeTicket) (match, ok bool) {
	switch {
	case c.field == fieldTitle && c.searchtype == "contains":
		return strings.Contains(strings.ToLower(t.Title), strings.ToLower(c.value)), true
	case c.field == fieldID && c.searchtype == "equals":
		return strconv.Itoa(t.ID) == c.value, true
	case c.field == fieldStatus && c.searchtype == "equals":
		return fmt.Sprint(t.Status) == c.value, true
	case c.field == fieldModified && (c.searchtype == "morethan" || c.searchtype == "lessthan"):
		at, err := time.Parse(glpiTime, c.value)
		if err != nil {
			return false, false
		}
		if c.searchtype == "morethan" {
			return t.Modified.After(at), true
		}
		return t.Modified.Before(at), true
	}
	return false, false
}

func (m *Mock) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cs, ok := criteria(q)
	if !ok {
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
	var found []FakeTicket
	for _, t := range m.tickets {
		keep := true
		for _, c := range cs {
			match, known := c.matches(t)
			if !known {
				refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
				return
			}
			keep = keep && match
		}
		if keep {
			found = append(found, t)
		}
	}
	switch sortBy, order := q.Get("sort"), strings.ToUpper(q.Get("order")); sortBy {
	case "":
		// Newest first: the client must not count on the order.
		slices.Reverse(found)
	case fieldModified, fieldID:
		slices.SortStableFunc(found, func(a, b FakeTicket) int {
			c := a.ID - b.ID
			if sortBy == fieldModified {
				c = a.Modified.Compare(b.Modified)
			}
			if order == "DESC" {
				return -c
			}
			return c
		})
	default:
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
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
	if m.pageLimit > 0 {
		end = min(end, from+m.pageLimit)
	}
	columns := map[string]bool{fieldID: true}
	for _, c := range cs {
		columns[c.field] = true
	}
	for i := 0; ; i++ {
		f, ok := q[fmt.Sprintf("forcedisplay[%d]", i)]
		if !ok {
			break
		}
		columns[first(f)] = true
	}
	out := map[string]any{"totalcount": total, "count": end - from}
	status := http.StatusOK
	if total > 0 {
		data := []map[string]any{}
		for _, t := range found[from:end] {
			row := map[string]any{}
			for c := range columns {
				switch c {
				case fieldTitle:
					row[c] = t.Title
				case fieldID:
					row[c] = t.ID
				case fieldStatus:
					row[c] = t.Status
				case fieldModified:
					row[c] = t.Modified.Format(glpiTime)
				}
			}
			data = append(data, row)
		}
		out["data"] = data
		w.Header().Set("Content-Range", fmt.Sprintf("%d-%d/%d", from, end-1, total))
		if end-from < total {
			status = http.StatusPartialContent
		}
	}
	m.answer(w, opSearch, status, out)
}

func (m *Mock) followups(w http.ResponseWriter, id int) {
	t := m.ticket(id)
	if t == nil {
		refuse(w, http.StatusNotFound, "ERROR_ITEM_NOT_FOUND")
		return
	}
	out := []map[string]any{}
	for _, f := range t.Followups {
		out = append(out, map[string]any{
			"id": f.ID, "itemtype": "Ticket", "items_id": t.ID, "content": f.Content, "is_private": boolInt(f.Private),
			"users_id": f.UserID, "date": f.Date.Format(glpiTime), "date_mod": f.Date.Format(glpiTime),
		})
	}
	m.answer(w, opFollowups, http.StatusOK, out)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (m *Mock) addFollowup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Input struct {
			Itemtype string `json:"itemtype"`
			ItemsID  int    `json:"items_id"`
			Content  string `json:"content"`
			Private  int    `json:"is_private"`
		} `json:"input"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil || in.Input.Itemtype != "Ticket" || in.Input.Content == "" {
		refuse(w, http.StatusBadRequest, "ERROR_BAD_ARRAY")
		return
	}
	n := m.followup(in.Input.ItemsID, in.Input.Content, in.Input.Private != 0, MockUserAPI)
	if n == 0 {
		refuse(w, http.StatusBadRequest, "ERROR_GLPI_ADD")
		return
	}
	m.answer(w, opAddFollowup, http.StatusCreated, map[string]any{"id": n, "message": ""})
}

// readDocument reads a multipart upload: a part uploadManifest holding
// {"input": {"name", "_filename": [name], "itemtype": "Ticket", "items_id"}}
// and the file in a part filename[0]. It returns the ticket it is linked to,
// or the code of a refusal.
func readDocument(w http.ResponseWriter, r *http.Request) (*FakeDocument, int, string) {
	r.Body = http.MaxBytesReader(w, r.Body, MockMaxDocument+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, 0, "ERROR_BAD_ARRAY"
	}
	var manifest struct {
		Input struct {
			Name     string   `json:"name"`
			Filename []string `json:"_filename"`
			Itemtype string   `json:"itemtype"`
			ItemsID  int      `json:"items_id"`
		} `json:"input"`
	}
	var doc *FakeDocument
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, "ERROR_UPLOAD_FILE_TOO_BIG_POST_MAX_SIZE"
		}
		switch part.FormName() {
		case "uploadManifest":
			if json.NewDecoder(io.LimitReader(part, 64<<10)).Decode(&manifest) != nil {
				return nil, 0, "ERROR_JSON_PAYLOAD_INVALID"
			}
		case "filename[0]":
			data, err := io.ReadAll(io.LimitReader(part, MockMaxDocument+1))
			if err != nil || len(data) > MockMaxDocument {
				return nil, 0, "ERROR_UPLOAD_FILE_TOO_BIG_POST_MAX_SIZE"
			}
			sum := sha256.Sum256(data)
			media := part.Header.Get("Content-Type")
			if _, _, err := mime.ParseMediaType(media); err != nil {
				media = "application/octet-stream"
			}
			doc = &FakeDocument{Filename: part.FileName(), MIME: media, Size: len(data), SHA256: hex.EncodeToString(sum[:]), data: data}
		}
	}
	if doc == nil || manifest.Input.Itemtype != "Ticket" || len(manifest.Input.Filename) != 1 || manifest.Input.Filename[0] != doc.Filename {
		return nil, 0, "ERROR_BAD_ARRAY"
	}
	doc.Name = manifest.Input.Name
	if doc.Name == "" {
		doc.Name = doc.Filename
	}
	return doc, manifest.Input.ItemsID, ""
}

func (m *Mock) addDocument(w http.ResponseWriter, doc *FakeDocument, linked int, refusal string) {
	if refusal != "" {
		refuse(w, http.StatusBadRequest, refusal)
		return
	}
	t := m.ticket(linked)
	if t == nil {
		refuse(w, http.StatusBadRequest, "ERROR_GLPI_ADD")
		return
	}
	if m.docBytes+doc.Size > MockMaxDocuments {
		refuse(w, http.StatusBadRequest, "ERROR_UPLOAD_FILE_TOO_BIG_POST_MAX_SIZE")
		return
	}
	now := m.now().UTC().Truncate(time.Second)
	doc.ID, doc.Date = m.nextItem, now
	m.nextItem++
	m.docBytes += doc.Size
	t.Documents = append(t.Documents, *doc)
	t.Modified = now
	m.answer(w, opAddDocument, http.StatusCreated, map[string]any{"id": doc.ID, "message": "",
		"upload_result": map[string]any{"filename": []map[string]any{{"name": doc.Filename, "size": doc.Size, "type": doc.MIME}}}})
}

func (m *Mock) documents(w http.ResponseWriter, id int) {
	t := m.ticket(id)
	if t == nil {
		refuse(w, http.StatusNotFound, "ERROR_ITEM_NOT_FOUND")
		return
	}
	out := []map[string]any{}
	for _, d := range t.Documents {
		out = append(out, map[string]any{"id": d.ID, "documents_id": d.ID, "itemtype": "Ticket", "items_id": t.ID, "date_creation": d.Date.Format(glpiTime)})
	}
	m.answer(w, opDocuments, http.StatusOK, out)
}

func (m *Mock) answer(w http.ResponseWriter, op string, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if b := m.body[op]; b != "" {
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
