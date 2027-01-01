package glpi

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// admin serves the admin plane of the mock, under /__admin/: what a person of
// the provider would do (move a ticket, answer it), and the faults a test
// wants. It is there only when an admin token was given, and answers 404
// otherwise, as to a wrong token.
//
//	GET  /__admin/tickets                     the tickets, follow-ups and documents (no content)
//	GET  /__admin/tickets/{id}/documents/{n}  the content of a document
//	POST /__admin/tickets/{id}/status         {"status": 5}
//	POST /__admin/tickets/{id}/followups      {"content": "…", "private": false}
//	POST /__admin/faults                      {"op": "create", "status": 500, "count": 1} (count -1: for ever)
//	                                          {"op": "get", "delay_ms": 2000} · {"op": "get", "body": "<html>"}
//	                                          {"op": "get", "clear": true} · {"lose": 1} · {"page_limit": 2}
//	                                          {"expire_sessions": true}
//	GET  /__admin/requests                    what the API received (no token)
//	POST /__admin/reset                       back to empty
func (m *Mock) admin(w http.ResponseWriter, r *http.Request) {
	if m.adminToken == "" || !same(r.Header.Get("X-Mock-Admin-Token"), m.adminToken) {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/__admin/"), "/"), "/")
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	switch {
	case get && len(parts) == 1 && parts[0] == "tickets":
		writeJSON(w, http.StatusOK, adminTickets(m.Tickets()))
	case get && len(parts) == 1 && parts[0] == "requests":
		writeJSON(w, http.StatusOK, m.Requests())
	case post && len(parts) == 1 && parts[0] == "reset":
		m.mu.Lock()
		m.reset()
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"reset": true})
	case post && len(parts) == 1 && parts[0] == "faults":
		m.adminFault(w, r)
	case len(parts) >= 3 && parts[0] == "tickets":
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch {
		case post && len(parts) == 3 && parts[2] == "status":
			m.adminStatus(w, r, id)
		case post && len(parts) == 3 && parts[2] == "followups":
			m.adminFollowup(w, r, id)
		case get && len(parts) == 4 && parts[2] == "documents":
			m.adminDocument(w, id, parts[3])
		default:
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

type adminFollowupView struct {
	ID      int       `json:"id"`
	Content string    `json:"content"`
	Private bool      `json:"private"`
	ByAPI   bool      `json:"by_api"`
	Date    time.Time `json:"date"`
}

type adminDocumentView struct {
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	Filename string    `json:"filename"`
	MIME     string    `json:"mime"`
	Size     int       `json:"size"`
	SHA256   string    `json:"sha256"`
	Date     time.Time `json:"date"`
}

type adminTicketView struct {
	ID        int                 `json:"id"`
	Title     string              `json:"title"`
	Content   string              `json:"content"`
	Category  int                 `json:"category"`
	Entity    int                 `json:"entity"`
	Status    any                 `json:"status"`
	Opened    time.Time           `json:"opened"`
	Modified  time.Time           `json:"modified"`
	Followups []adminFollowupView `json:"followups"`
	Documents []adminDocumentView `json:"documents"`
}

func adminTickets(ts []FakeTicket) []adminTicketView {
	out := []adminTicketView{}
	for _, t := range ts {
		v := adminTicketView{ID: t.ID, Title: t.Title, Content: t.Content, Category: t.Category, Entity: t.Entity,
			Status: t.Status, Opened: t.Opened, Modified: t.Modified, Followups: []adminFollowupView{}, Documents: []adminDocumentView{}}
		for _, f := range t.Followups {
			v.Followups = append(v.Followups, adminFollowupView{ID: f.ID, Content: f.Content, Private: f.Private, ByAPI: f.UserID == MockUserAPI, Date: f.Date})
		}
		for _, d := range t.Documents {
			v.Documents = append(v.Documents, adminDocumentView{ID: d.ID, Name: d.Name, Filename: d.Filename, MIME: d.MIME, Size: d.Size, SHA256: d.SHA256, Date: d.Date})
		}
		out = append(out, v)
	}
	return out
}

func decode(r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v) == nil
}

func (m *Mock) adminStatus(w http.ResponseWriter, r *http.Request, id int) {
	var in struct {
		Status *int `json:"status"`
	}
	if !decode(r, &in) || in.Status == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `want {"status": <number>}`})
		return
	}
	m.mu.Lock()
	known := m.ticket(id) != nil
	m.mu.Unlock()
	if !known {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such ticket"})
		return
	}
	m.SetStatus(id, *in.Status)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": *in.Status})
}

func (m *Mock) adminFollowup(w http.ResponseWriter, r *http.Request, id int) {
	var in struct {
		Content string `json:"content"`
		Private bool   `json:"private"`
	}
	if !decode(r, &in) || in.Content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `want {"content": "…", "private": false}`})
		return
	}
	n := m.AddFollowup(id, in.Content, in.Private)
	if n == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such ticket"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": n})
}

func (m *Mock) adminDocument(w http.ResponseWriter, id int, num string) {
	n, err := strconv.Atoi(num)
	m.mu.Lock()
	var doc *FakeDocument
	if t := m.ticket(id); t != nil && err == nil {
		for i := range t.Documents {
			if t.Documents[i].ID == n {
				doc = &t.Documents[i]
			}
		}
	}
	var data []byte
	var name string
	if doc != nil {
		data, name = doc.data, doc.Filename
	}
	m.mu.Unlock()
	if doc == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such document"})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

var knownOps = map[string]bool{
	opInit: true, opKill: true, opSearch: true, opCreate: true, opGet: true,
	opFollowups: true, opAddFollowup: true, opAddDocument: true, opDocuments: true,
}

func (m *Mock) adminFault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op             string `json:"op"`
		Status         int    `json:"status"`
		Count          int    `json:"count"`
		DelayMS        int    `json:"delay_ms"`
		Body           string `json:"body"`
		Clear          bool   `json:"clear"`
		Lose           int    `json:"lose"`
		PageLimit      *int   `json:"page_limit"`
		ExpireSessions bool   `json:"expire_sessions"`
	}
	ok := decode(r, &in) && in.Count >= -1 && in.Lose >= 0 && in.DelayMS >= 0 &&
		(in.Status == 0 || (in.Status >= 400 && in.Status <= 599)) && (in.PageLimit == nil || *in.PageLimit >= 0)
	perOp := in.Status != 0 || in.DelayMS > 0 || in.Body != "" || in.Clear
	if !ok || (perOp && !knownOps[in.Op]) || (!perOp && in.Op != "") ||
		(!perOp && in.Lose == 0 && in.PageLimit == nil && !in.ExpireSessions) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a known op with status, delay_ms, body or clear; or lose, page_limit, expire_sessions"})
		return
	}
	if in.Clear {
		m.Status(in.Op, 0, 0)
		m.Delay(in.Op, 0)
		m.Body(in.Op, "")
	}
	if in.Status != 0 {
		count := in.Count
		if count == 0 {
			count = 1
		}
		m.Status(in.Op, in.Status, count)
	}
	if in.DelayMS > 0 {
		m.Delay(in.Op, time.Duration(in.DelayMS)*time.Millisecond)
	}
	if in.Body != "" {
		m.Body(in.Op, in.Body)
	}
	if in.Lose > 0 {
		m.LoseCreateAnswers(in.Lose)
	}
	if in.PageLimit != nil {
		m.PageLimit(*in.PageLimit)
	}
	if in.ExpireSessions {
		m.ExpireSessions()
	}
	writeJSON(w, http.StatusOK, map[string]any{"set": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
