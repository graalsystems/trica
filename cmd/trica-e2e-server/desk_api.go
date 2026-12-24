package main

// A mock of /api/v1/desk/ for the browser tests of the portal: invented types and people,
// held in memory. The shapes follow web/openapi.json; the rules are only as many as the
// pages need.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type deskMock struct {
	idp *idp
	mu  sync.Mutex
	// tickets in the order they were filed; filed finds one by who filed it and under
	// which key.
	tickets []*mockTicket
	filed   map[string]*mockTicket
}

// mockTicket is a ticket as GET /desk/tickets/{id} answers it, but for what depends on who
// reads it.
type mockTicket struct {
	doc   obj
	owner string // the subject of who filed it
}

func text(en, fr string) obj { return obj{"en": en, "fr": fr} }

func question(key, kind, en, fr string, required bool, extra obj) obj {
	f := obj{"key": key, "kind": kind, "label": text(en, fr), "help": obj{}, "required": required,
		"choices": []obj{}, "share_with_provider": false}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

func priced(key, en, fr string, cents int) obj {
	return obj{"key": key, "label": text(en, fr), "price_cents": cents, "currency": "EUR"}
}

func choice(key, en, fr string) obj { return obj{"key": key, "label": text(en, fr)} }

var deskTypes = []obj{
	{"key": "standard-hardware", "kind": "request", "title": text("Standard hardware", "Matériel standard"),
		"description": text("A computer or a screen from the standard list.", "Un ordinateur ou un écran de la liste."),
		"may_file":    true, "may_file_for_others": false, "revision": 1, "amount_from": "item",
		"fields": []obj{
			question("item", "choice", "Model", "Modèle", true, obj{"share_with_provider": true, "choices": []obj{
				priced("laptop-dev", "Laptop, developer profile", "Portable, profil développeur", 210000),
				priced("laptop", "Laptop", "Portable", 140000),
				priced("screen", "Screen", "Écran", 30000),
			}}),
			question("reason", "choice", "Reason", "Motif", true, obj{"choices": []obj{
				choice("new-joiner", "New joiner", "Arrivée"), choice("replacement", "Replacement", "Remplacement"),
			}}),
			question("delivery_site", "text", "Delivery site", "Site de livraison", false, obj{"share_with_provider": true}),
		}},
	{"key": "software-licence", "kind": "request", "title": text("Software licence", "Licence logicielle"),
		"description": text("A seat on a paid product.", "Un siège sur un produit payant."),
		"may_file":    true, "may_file_for_others": true, "revision": 1, "amount_from": "product",
		"fields": []obj{
			question("product", "choice", "Product", "Produit", true, obj{"choices": []obj{
				priced("meetings", "Meetings, premium", "Réunions, premium", 12000),
			}}),
		}},
}

func newDesk(p *idp) http.Handler {
	d := &deskMock{idp: p, filed: map[string]*mockTicket{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /types", d.as(func(w http.ResponseWriter, _ *http.Request, _ persona) {
		writeJSON(w, http.StatusOK, obj{"revision": 1, "types": deskTypes})
	}))
	mux.HandleFunc("GET /types/{type}", d.as(func(w http.ResponseWriter, r *http.Request, _ persona) {
		if t := deskType(r.PathValue("type")); t != nil {
			writeJSON(w, http.StatusOK, t)
			return
		}
		problem(w, http.StatusNotFound, "not-found", "no such request type")
	}))
	mux.HandleFunc("POST /tickets/preview", d.as(func(w http.ResponseWriter, r *http.Request, _ persona) {
		if in, ok := readFiling(w, r); ok {
			writeJSON(w, http.StatusOK, obj{"type": in.Type, "title": in.title, "revision": 1, "state": "awaiting_approval",
				"amount_cents": in.cents, "currency": "EUR",
				"approvals": []obj{{"stage": 1, "group": in.group(), "holder": in.group(), "blocked": false}}})
		}
	}))
	mux.HandleFunc("POST /tickets", d.as(d.file))
	mux.HandleFunc("GET /tickets", d.as(d.list))
	return mux
}

// as answers for a persona who may use the desk, one request at a time.
func (d *deskMock) as(h func(http.ResponseWriter, *http.Request, persona)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, ok := caller(d.idp, w, r)
		if !ok {
			return
		}
		if !who.may("desk.use") {
			problem(w, http.StatusForbidden, "forbidden", "desk.use is required")
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		h(w, r, who)
	}
}

func deskType(key string) obj {
	for _, t := range deskTypes {
		if t["key"] == key {
			return t
		}
	}
	return nil
}

type filing struct {
	Type    string         `json:"type"`
	Answers map[string]any `json:"answers"`
	For     map[string]any `json:"for"`
	Key     string         `json:"idempotency_key"`

	def     obj
	title   string
	cents   int
	answers []obj
}

// group is who approves: PROC-like thresholds, one line.
func (f *filing) group() string {
	if f.cents < 50000 {
		return "purchasing-under-500"
	}
	return "purchasing"
}

// readFiling reads a filing and puts its answers in words, refusing a required question
// left unanswered as the server does.
func readFiling(w http.ResponseWriter, r *http.Request) (*filing, bool) {
	var in filing
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		problem(w, http.StatusBadRequest, "invalid-request", "unreadable body")
		return nil, false
	}
	if in.def = deskType(in.Type); in.def == nil {
		problem(w, http.StatusUnprocessableEntity, "unknown-type", "there is no such request type")
		return nil, false
	}
	var wrong []obj
	for _, f := range in.def["fields"].([]obj) {
		key := f["key"].(string)
		v, ok := in.Answers[key]
		if !ok {
			if f["required"].(bool) {
				wrong = append(wrong, obj{"field": key, "message": "is required"})
			}
			continue
		}
		a := obj{"field": key, "kind": f["kind"], "label": f["label"], "value": v, "choices": []obj{}}
		for _, c := range f["choices"].([]obj) {
			if c["key"] == v {
				a["choices"] = []obj{c}
				if key == in.def["amount_from"] {
					in.cents, _ = c["price_cents"].(int)
					in.title = c["label"].(obj)["en"].(string)
				}
			}
		}
		in.answers = append(in.answers, a)
	}
	if wrong != nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(obj{"type": "urn:trica:problem:invalid-form", "title": "Unprocessable content",
			"status": http.StatusUnprocessableEntity, "detail": "the submission is not accepted", "errors": wrong})
		return nil, false
	}
	return &in, true
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (d *deskMock) file(w http.ResponseWriter, r *http.Request, who persona) {
	in, ok := readFiling(w, r)
	if !ok {
		return
	}
	if t := d.filed[who.subject+"/"+in.Key]; in.Key != "" && t != nil {
		writeJSON(w, http.StatusOK, t.doc)
		return
	}
	n := len(d.tickets) + 1
	t := &mockTicket{owner: who.subject, doc: obj{
		"id": fmt.Sprintf("0b000000-0000-4000-8000-%012x", n), "key": fmt.Sprintf("REQ-%06d", n), "kind": "request",
		"type": in.Type, "title": in.title, "state": "awaiting_approval", "amount_cents": in.cents, "currency": "EUR",
		"version": 1, "created_at": now(), "updated_at": now(),
		"requester_email": who.email(), "requester_name": who.name, "filed_by_email": who.email(), "filed_via": "portal",
		"answers": in.answers,
		"approvals": []obj{{"id": fmt.Sprintf("0c000000-0000-4000-8000-%012x", n), "stage": 1, "group": in.group(),
			"holder": in.group(), "state": "requested", "blocked": false, "may_decide": false, "requested_at": now()}},
		"tasks": []obj{}, "comments": []obj{}, "duplicates": []obj{}, "allowed": []string{}, "blocked": []obj{},
	}}
	d.tickets = append(d.tickets, t)
	if in.Key != "" {
		d.filed[who.subject+"/"+in.Key] = t
	}
	writeJSON(w, http.StatusCreated, t.doc)
}

// list is "my requests": newest first.
func (d *deskMock) list(w http.ResponseWriter, _ *http.Request, who persona) {
	items := []obj{}
	for i := len(d.tickets) - 1; i >= 0; i-- {
		if t := d.tickets[i]; t.owner == who.subject {
			items = append(items, t.doc)
		}
	}
	writeJSON(w, http.StatusOK, obj{"items": items, "total": len(items), "limit": 50, "offset": 0})
}
