package main

// A mock of /api/v1/desk/ for the browser tests of the portal: invented types and people,
// held in memory. The shapes follow web/openapi.json; the rules are only as many as the
// pages need.

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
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

// groupLabels name the groups of the mock desk for a reader.
var groupLabels = map[string]obj{
	"purchasing-under-500": text("Small purchases", "Petits achats"),
	"purchasing":           text("Purchasing", "Achats"),
	"office-admin":         text("Office administration", "Administration"),
}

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
	{"key": "device-issue", "kind": "request", "title": text("Device issue", "Problème d’équipement"),
		"description": text("A problem with a computer.", "Un problème avec un ordinateur."),
		"may_file":    true, "may_file_for_others": true, "revision": 1,
		"fields": []obj{
			question("device", "object", "Device", "Équipement", false, obj{"source": "requester_devices"}),
			question("what", "text", "What happens", "Ce qui se passe", false, nil),
		}},
}

// deviceStock is what the mock desk knows of the devices of people, by address.
var deviceStock = map[string][]obj{
	"alice@example.test": {{"id": "d0000000-0000-4000-8000-000000000001", "name": "lap-alice", "model": "Laptop 14", "os": "Windows 11", "serial": "SN-A1"}},
	"bob@example.test": {
		{"id": "d0000000-0000-4000-8000-000000000002", "name": "lap-bob-1", "model": "Laptop 16", "os": "macOS 15", "serial": "SN-B1"},
		{"id": "d0000000-0000-4000-8000-000000000003", "name": "lap-bob-2", "model": "Laptop 13", "os": "Windows 11", "serial": "SN-B2"},
	},
}

// deviceOf finds a device offered to an address.
func deviceOf(email, id string) obj {
	for _, d := range deviceStock[email] {
		if d["id"] == id {
			return d
		}
	}
	return nil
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
	// The devices of the caller, or of who they file for: the desk's rule, in short.
	mux.HandleFunc("GET /types/{type}/fields/{field}/options", d.as(func(w http.ResponseWriter, r *http.Request, who persona) {
		email := strings.ToLower(r.URL.Query().Get("for"))
		if email == "" || email == who.email() {
			email = who.email()
		} else if t := deskType(r.PathValue("type")); t == nil || t["may_file_for_others"] != true {
			problem(w, http.StatusForbidden, "not-allowed", "you may not look this up")
			return
		}
		items := []obj{}
		items = append(items, deviceStock[email]...)
		writeJSON(w, http.StatusOK, obj{"items": items})
	}))
	mux.HandleFunc("GET /people", d.as(func(w http.ResponseWriter, r *http.Request, _ persona) {
		q := strings.ToLower(r.URL.Query().Get("q"))
		items := []obj{}
		for _, name := range slices.Sorted(maps.Keys(personas)) {
			if p := personas[name]; name != "" && len(q) >= 3 && strings.Contains(strings.ToLower(p.name+" "+p.email()), q) {
				items = append(items, obj{"name": p.name, "email": p.email()})
			}
		}
		writeJSON(w, http.StatusOK, obj{"items": items})
	}))
	mux.HandleFunc("POST /tickets/preview", d.as(func(w http.ResponseWriter, r *http.Request, who persona) {
		if in, ok := readFiling(w, r, who); ok {
			writeJSON(w, http.StatusOK, obj{"type": in.Type, "title": in.title, "title_text": in.words, "revision": 1, "state": "awaiting_approval",
				"amount_cents": in.cents, "currency": "EUR",
				"approvals": []obj{{"stage": 1, "group": in.group(), "group_label": groupLabels[in.group()],
					"holder": in.group(), "holder_label": groupLabels[in.group()], "blocked": false}}})
		}
	}))
	mux.HandleFunc("POST /tickets", d.as(d.file))
	mux.HandleFunc("GET /tickets", d.as(d.list))
	mux.HandleFunc("GET /tickets/{key}", d.on(d.read))
	mux.HandleFunc("POST /tickets/{key}/comments", d.on(d.comment))
	mux.HandleFunc("POST /tickets/{key}/cancel", d.on(d.cancel))
	mux.HandleFunc("POST /tickets/{key}/approvals/{approval}/decision", d.on(d.decide))
	mux.HandleFunc("GET /approvals", d.as(d.inbox))
	d.handling(mux)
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
	words   obj // title in each language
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
func readFiling(w http.ResponseWriter, r *http.Request, who persona) (*filing, bool) {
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
		if f["kind"] == "object" {
			if !objectAnswer(&in, a, v, who) {
				wrong = append(wrong, obj{"field": key, "message": "is not a device you may choose"})
				continue
			}
		}
		for _, c := range f["choices"].([]obj) {
			if c["key"] == v {
				a["choices"] = []obj{c}
				if key == in.def["amount_from"] {
					in.cents, _ = c["price_cents"].(int)
					in.words = c["label"].(obj)
					in.title = in.words["en"].(string)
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

// objectAnswer copies the device an answer chooses, as the desk does at filing: only one the
// requester is offered. Words are taken as they are.
func objectAnswer(in *filing, a obj, v any, who persona) bool {
	m, _ := v.(map[string]any)
	if _, words := m["text"]; words {
		return true
	}
	email := who.email()
	if f := in.For["email"]; f != nil {
		email, _ = f.(string)
	}
	id, _ := m["id"].(string)
	d := deviceOf(strings.ToLower(email), id)
	if d == nil {
		return false
	}
	a["value"] = obj{"id": d["id"], "name": d["name"], "model": d["model"], "os": d["os"], "serial": d["serial"]}
	a["object"] = obj{"id": d["id"], "name": d["name"], "model": d["model"], "os": d["os"], "serial": d["serial"], "openable": false}
	return true
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (d *deskMock) file(w http.ResponseWriter, r *http.Request, who persona) {
	in, ok := readFiling(w, r, who)
	if !ok {
		return
	}
	if t := d.filed[who.subject+"/"+in.Key]; in.Key != "" && t != nil {
		writeJSON(w, http.StatusOK, t.view(who))
		return
	}
	n := len(d.tickets) + 1
	t := &mockTicket{owner: who.subject, doc: obj{
		"id": fmt.Sprintf("0b000000-0000-4000-8000-%012x", n), "key": fmt.Sprintf("REQ-%06d", n), "kind": "request",
		"type": in.Type, "title": in.title, "title_text": in.words, "state": "awaiting_approval", "amount_cents": in.cents, "currency": "EUR",
		"version": 1, "created_at": now(), "updated_at": now(),
		"requester_email": who.email(), "requester_name": who.name, "filed_by_email": who.email(), "filed_via": "portal",
		"answers": in.answers,
		"approvals": []obj{{"id": fmt.Sprintf("0c000000-0000-4000-8000-%012x", n), "stage": 1, "group": in.group(),
			"group_label": groupLabels[in.group()], "holder": in.group(), "holder_label": groupLabels[in.group()], "state": "requested", "blocked": false, "may_decide": false, "requested_at": now()}},
		"tasks": []obj{}, "comments": []obj{}, "duplicates": []obj{}, "allowed": []string{}, "blocked": []obj{},
	}}
	d.tickets = append(d.tickets, t)
	if in.Key != "" {
		d.filed[who.subject+"/"+in.Key] = t
	}
	writeJSON(w, http.StatusCreated, t.view(who))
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

// on answers for the ticket named in the path, to who may see it: whoever filed it, who is
// in a group that approves or handles it. Anybody else is told it does not exist.
func (d *deskMock) on(h func(http.ResponseWriter, *http.Request, persona, *mockTicket)) http.HandlerFunc {
	return d.as(func(w http.ResponseWriter, r *http.Request, who persona) {
		for _, t := range d.tickets {
			if t.doc["key"] == r.PathValue("key") && t.seenBy(who) {
				h(w, r, who, t)
				return
			}
		}
		problem(w, http.StatusNotFound, "not-found", "no such ticket")
	})
}

func (t *mockTicket) lines() []obj { return t.doc["approvals"].([]obj) }

func (t *mockTicket) mayDecide(who persona, line obj) bool {
	return line["state"] == "requested" && t.owner != who.subject && slices.Contains(who.groups, line["holder"].(string))
}

func (t *mockTicket) seenBy(who persona) bool {
	return t.owner == who.subject || len(who.groups) > 0
}

// view is the ticket as who reads it: what they may decide and do.
func (t *mockTicket) view(who persona) obj {
	out := obj{}
	maps.Copy(out, t.doc)
	allowed := []string{"comment"}
	lines := []obj{}
	for _, l := range t.lines() {
		v := obj{}
		maps.Copy(v, l)
		if t.mayDecide(who, l) {
			v["may_decide"] = true
			allowed = append(allowed, "decide")
		}
		lines = append(lines, v)
	}
	if t.owner == who.subject && t.doc["state"] == "awaiting_approval" {
		allowed = append(allowed, "cancel")
	}
	if len(who.groups) > 0 {
		allowed = append(allowed, "comment_internal")
	}
	comments := []obj{}
	for _, c := range t.doc["comments"].([]obj) {
		if c["visibility"] != "internal" || len(who.groups) > 0 {
			comments = append(comments, c)
		}
	}
	tasks, allowed := t.work(who, allowed)
	out["approvals"], out["allowed"], out["comments"], out["tasks"] = lines, allowed, comments, tasks
	return out
}

func (t *mockTicket) touch(state string) {
	t.doc["state"], t.doc["updated_at"] = state, now()
	t.doc["version"] = t.doc["version"].(int) + 1
}

func (d *deskMock) read(w http.ResponseWriter, _ *http.Request, who persona, t *mockTicket) {
	writeJSON(w, http.StatusOK, t.view(who))
}

func (d *deskMock) comment(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket) {
	var in struct {
		Body       string `json:"body"`
		Visibility string `json:"visibility"`
		Key        string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Body == "" {
		problem(w, http.StatusBadRequest, "invalid-request", "a comment has a text")
		return
	}
	comments := t.doc["comments"].([]obj)
	c := obj{"id": fmt.Sprintf("%s-%d", t.doc["key"], len(comments)+1), "body": in.Body, "visibility": in.Visibility,
		"purpose": "note", "author_kind": "user", "author_name": who.name, "author_email": who.email(), "created_at": now()}
	t.doc["comments"] = append(comments, c)
	writeJSON(w, http.StatusCreated, c)
}

func (d *deskMock) cancel(w http.ResponseWriter, _ *http.Request, who persona, t *mockTicket) {
	if t.owner != who.subject || t.doc["state"] != "awaiting_approval" {
		problem(w, http.StatusConflict, "transition", "it can no longer be withdrawn")
		return
	}
	for _, l := range t.lines() {
		l["state"] = "cancelled"
	}
	t.touch("cancelled")
	writeJSON(w, http.StatusOK, t.view(who))
}

func (d *deskMock) decide(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket) {
	var in struct {
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || (in.Verdict != "approve" && in.Verdict != "reject") ||
		(in.Verdict == "reject" && in.Reason == "") {
		problem(w, http.StatusBadRequest, "invalid-request", "a verdict, with a reason to reject")
		return
	}
	for _, l := range t.lines() {
		if l["id"] != r.PathValue("approval") {
			continue
		}
		if !t.mayDecide(who, l) {
			problem(w, http.StatusForbidden, "not-eligible", "you are not who may decide this line")
			return
		}
		l["decided_by_name"], l["decided_by_email"], l["decided_at"], l["comment"] = who.name, who.email(), now(), in.Reason
		if in.Verdict == "reject" {
			l["state"] = "rejected"
			t.touch("rejected")
		} else {
			l["state"] = "approved"
			d.approved(t)
		}
		writeJSON(w, http.StatusOK, t.view(who))
		return
	}
	problem(w, http.StatusNotFound, "not-found", "no such approval line")
}

// approved opens a ticket whose line was approved, with the order to hand to a provider.
func (d *deskMock) approved(t *mockTicket) {
	t.doc["tasks"] = []obj{{"id": t.doc["key"].(string) + "-order", "key": "order", "label": text("Order it", "Le commander"),
		"kind": "external", "group": handlers, "group_label": groupLabels[handlers], "provider": "Example supplier", "state": "open", "allowed": []string{}}}
	t.touch("open")
}

func (d *deskMock) inbox(w http.ResponseWriter, _ *http.Request, who persona) {
	items := []obj{}
	for _, t := range d.tickets {
		for _, l := range t.lines() {
			if t.mayDecide(who, l) {
				items = append(items, obj{"ticket": t.doc, "approval": l, "duplicates": []obj{}})
			}
		}
	}
	writeJSON(w, http.StatusOK, obj{"items": items})
}
