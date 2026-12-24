package main

import (
	"encoding/json"
	"net/http"
	"slices"
)

// The handling half of the mock desk: one external task per approved ticket, handed to a
// provider by hand by a member of its group, then recorded as done.

// handlers is the group that handles what was approved.
const handlers = "office-admin"

func (d *deskMock) handling(mux *http.ServeMux) {
	mux.HandleFunc("GET /tasks", d.as(d.queue))
	mux.HandleFunc("GET /tickets/{key}/tasks/{task}/handoff", d.on(d.task(d.handoff)))
	mux.HandleFunc("POST /tickets/{key}/tasks/{task}/send", d.on(d.task(d.send)))
	mux.HandleFunc("PUT /tickets/{key}/tasks/{task}/reference", d.on(d.task(d.reference)))
	mux.HandleFunc("POST /tickets/{key}/tasks/{task}/complete", d.on(d.task(d.complete)))
}

func (t *mockTicket) tasks() []obj { return t.doc["tasks"].([]obj) }

// work is the tasks as who reads them: what they may do on each, and nothing of what a
// provider was told unless they handle it.
func (t *mockTicket) work(who persona, allowed []string) ([]obj, []string) {
	member := slices.Contains(who.groups, handlers)
	out := []obj{}
	for _, k := range t.tasks() {
		v := obj{}
		for name, value := range k {
			if member || (name != "handoff_text" && name != "result_note") {
				v[name] = value
			}
		}
		may := []string{}
		switch {
		case !member:
		case k["state"] == "open":
			may = []string{"complete", "send"}
		case k["state"] == "waiting_external":
			may = []string{"complete", "set_reference"}
		}
		v["allowed"] = may
		out = append(out, v)
	}
	if t.doc["state"] == "resolved" && t.owner == who.subject {
		allowed = append(allowed, "reopen")
	}
	return out, allowed
}

// task answers for the task named in the path, to a member of the group that handles it.
func (d *deskMock) task(h func(http.ResponseWriter, *http.Request, persona, *mockTicket, obj)) func(http.ResponseWriter, *http.Request, persona, *mockTicket) {
	return func(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket) {
		for _, k := range t.tasks() {
			if k["id"] == r.PathValue("task") && slices.Contains(who.groups, handlers) {
				h(w, r, who, t, k)
				return
			}
		}
		problem(w, http.StatusForbidden, "not-allowed", "you do not handle this task")
	}
}

func handoffText(t *mockTicket) (title, body string) {
	key := t.doc["key"].(string)
	return "[" + key + "] " + t.doc["title"].(string), "Please order: " + t.doc["title"].(string) + ".\nOur reference: " + key + "."
}

func (d *deskMock) handoff(w http.ResponseWriter, _ *http.Request, _ persona, t *mockTicket, k obj) {
	title, body := handoffText(t)
	writeJSON(w, http.StatusOK, obj{"provider": k["provider"], "automatic": false, "new_ticket_url": "https://supplier.example.test/new",
		"reference": t.doc["key"], "title": title, "body": body, "digest": t.doc["key"].(string) + "-text"})
}

func (d *deskMock) send(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket, k obj) {
	var in struct {
		Digest    string `json:"digest"`
		Reference string `json:"reference"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Digest != t.doc["key"].(string)+"-text" || k["state"] != "open" {
		problem(w, http.StatusConflict, "handoff-changed", "the text is not the one that was read, or it was already sent")
		return
	}
	_, body := handoffText(t)
	k["state"], k["handoff_text"], k["external_ref"], k["handed_at"] = "waiting_external", body, in.Reference, now()
	t.touch("in_progress")
	writeJSON(w, http.StatusOK, t.view(who))
}

func (d *deskMock) reference(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket, k obj) {
	var in struct {
		Reference string `json:"reference"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Reference == "" || k["state"] != "waiting_external" {
		problem(w, http.StatusBadRequest, "invalid-request", "a reference, on a task the provider holds")
		return
	}
	k["external_ref"] = in.Reference
	writeJSON(w, http.StatusOK, t.view(who))
}

func (d *deskMock) complete(w http.ResponseWriter, r *http.Request, who persona, t *mockTicket, k obj) {
	var in struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || k["state"] == "done" {
		problem(w, http.StatusConflict, "transition", "it is already done")
		return
	}
	k["state"], k["result_note"], k["done_at"] = "done", in.Note, now()
	t.touch("resolved")
	writeJSON(w, http.StatusOK, t.view(who))
}

func (d *deskMock) queue(w http.ResponseWriter, _ *http.Request, who persona) {
	items := []obj{}
	for _, t := range d.tickets {
		tasks, _ := t.work(who, nil)
		for _, k := range tasks {
			if slices.Contains(who.groups, handlers) && k["state"] != "done" {
				items = append(items, obj{"ticket": t.doc, "task": k})
			}
		}
	}
	writeJSON(w, http.StatusOK, obj{"items": items})
}
