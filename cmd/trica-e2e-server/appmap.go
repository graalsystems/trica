package main

import (
	"net/http"
	"slices"

	"github.com/graalsystems/trica/internal/appmap"
)

// The application map of the mock: invented applications, in the server's own
// types, so that a field it renames fails to compile here.

const (
	idShop     = 0x3001
	idBilling  = 0x3002
	idIdentity = 0x3003
	idReports  = 0x3004
)

func applications() []appmap.App {
	return []appmap.App{
		{ID: oid(idBilling), Name: "billing", Display: "Billing", Domain: "finance", Criticality: "critical", Hosting: "self", Instances: map[string]int{"prod": 2}, Health: "Healthy"},
		{ID: oid(idIdentity), Name: "identity", Display: "Identity", Domain: "platform", Criticality: "critical", Hosting: "saas", Instances: map[string]int{}},
		{ID: oid(idReports), Name: "reports", Display: "Reports", Domain: "finance", Criticality: "low", Hosting: "self", Instances: map[string]int{"prod": 1}, Health: "Progressing"},
		{ID: oid(idShop), Name: "shop", Display: "Shop", Domain: "commerce", Criticality: "high", Hosting: "self", Owner: "team-web", Instances: map[string]int{"dev": 1, "prod": 1}, Health: "Degraded"},
	}
}

func applicationLinks() []appmap.Link {
	evidence := func(from, to int, kind, level string) appmap.Link {
		return appmap.Link{From: oid(from), To: oid(to), Kinds: map[string]int{"relies_on": 1}, Evidence: map[string]int{kind: 1}, Level: level, Confidence: "deduced"}
	}
	return []appmap.Link{
		evidence(idBilling, idIdentity, "argocd_resource", "medium"),
		evidence(idReports, idBilling, "network_policy", "high"),
		{From: oid(idShop), To: oid(idBilling), Kinds: map[string]int{"depends_on": 1, "relies_on": 1}, Impact: "to_from", Declared: true, Evidence: map[string]int{"registry": 1}, Level: "low", Confidence: "declared"},
		{From: oid(idShop), To: oid(idIdentity), Kinds: map[string]int{"depends_on": 1}, Impact: "to_from", Declared: true, Evidence: map[string]int{}, Confidence: "declared"},
	}
}

// applicationMap answers GET /applications/map with `filter` and `id`.
func (a *api) applicationMap(w http.ResponseWriter, r *http.Request) {
	filter, focus := r.URL.Query().Get("filter"), r.URL.Query().Get("id")
	m := appmap.Map{Applications: applications(), Links: []appmap.Link{}}
	for _, l := range applicationLinks() {
		if (filter == appmap.FilterUndeclared && l.Declared) || (filter == appmap.FilterUnevidenced && (!l.Declared || l.Kinds["relies_on"] > 0)) {
			continue
		}
		if focus != "" {
			if l.From != focus && l.To != focus {
				continue
			}
			l.Members = members(l)
			l.MembersTotal = len(l.Members)
		}
		m.Links = append(m.Links, l)
	}
	for i := range m.Applications {
		id := m.Applications[i].ID
		m.Applications[i].LinksOut = len(slices.DeleteFunc(slices.Clone(m.Links), func(l appmap.Link) bool { return l.From != id }))
		m.Applications[i].LinksIn = len(slices.DeleteFunc(slices.Clone(m.Links), func(l appmap.Link) bool { return l.To != id }))
	}
	if focus != "" {
		m.Applications = slices.DeleteFunc(m.Applications, func(x appmap.App) bool {
			return x.ID != focus && x.LinksIn == 0 && x.LinksOut == 0
		})
	}
	writeJSON(w, http.StatusOK, m)
}

// members says a relation behind a link, between the two applications.
func members(l appmap.Link) []appmap.Member {
	ref := func(id string) appmap.Ref {
		a := applicationByID(id)
		return appmap.Ref{ID: id, Type: "application", Display: a.Display}
	}
	var out []appmap.Member
	for _, typ := range []string{"depends_on", "relies_on"} {
		if l.Kinds[typ] == 0 {
			continue
		}
		m := appmap.Member{Type: typ, From: ref(l.From), To: ref(l.To), Source: "declared:lab-file", Confidence: "declared"}
		if typ == "relies_on" {
			m.Source, m.Confidence = "kubernetes:lab", "deduced"
			m.Attributes = map[string]any{"reasons": []string{"image from registry.example.org"}}
		}
		out = append(out, m)
	}
	return out
}

func applicationByID(id string) *appmap.App {
	for _, a := range applications() {
		if a.ID == id {
			return &a
		}
	}
	return nil
}

// applicationObject answers the pages of an application: the object, and
// nothing recorded around it. The applications are kept out of the inventory,
// whose counts other pages are tested on.
func applicationObject(w http.ResponseWriter, app *appmap.App, sub string) {
	switch sub {
	case "":
		writeJSON(w, http.StatusOK, obj{"id": app.ID, "type": "application", "display": app.Display, "status": "active", "attributes": obj{"name": app.Name, "display_name": app.Display}, "created_at": t0, "observed": false})
	case "relations", "timeline":
		writeJSON(w, http.StatusOK, page([]obj{}))
	case "provenance":
		writeJSON(w, http.StatusOK, obj{"object_id": app.ID, "attributes": []obj{}})
	case "faces":
		writeJSON(w, http.StatusOK, obj{"faces": []obj{}, "parts": []obj{}, "truncated": false})
	default:
		problem(w, http.StatusNotFound, "not-found", "No such endpoint")
	}
}

// impact answers GET /impact for one application: those that declare they
// depend on it go down.
func (a *api) impact(w http.ResponseWriter, r *http.Request) {
	failed := applicationByID(r.URL.Query().Get("objects"))
	if failed == nil {
		problem(w, http.StatusNotFound, "not-found", "No such object")
		return
	}
	items := []obj{}
	for _, l := range applicationLinks() {
		if l.To == failed.ID && l.Declared {
			items = append(items, obj{"id": l.From, "type": "application", "display": applicationByID(l.From).Display, "state": "down", "rule": "depends_on", "cause": failed.ID, "depth": 1})
		}
	}
	writeJSON(w, http.StatusOK, obj{
		"failed":   []obj{{"id": failed.ID, "type": "application", "display": failed.Display}},
		"affected": len(items), "down": len(items), "degraded": 0,
		"down_by_type": obj{"application": len(items)}, "degraded_by_type": obj{},
		"total": len(items), "limit": 50, "offset": 0, "items": items,
	})
}
