package main

// A mock of /api/v1/desk/ for the browser tests of the portal: invented types, held in
// memory. The shapes follow web/openapi.json.

import (
	"net/http"
	"sync"
)

type deskMock struct {
	idp *idp
	mu  sync.Mutex
}

func text(en, fr string) obj { return obj{"en": en, "fr": fr} }

var deskTypes = []obj{
	{"key": "standard-hardware", "kind": "request", "title": text("Standard hardware", "Matériel standard"),
		"description": text("A computer or a screen from the standard list.", "Un ordinateur ou un écran de la liste."),
		"may_file":    true, "may_file_for_others": false},
	{"key": "software-licence", "kind": "request", "title": text("Software licence", "Licence logicielle"),
		"description": text("A seat on a paid product.", "Un siège sur un produit payant."),
		"may_file":    true, "may_file_for_others": false},
}

func newDesk(p *idp) http.Handler {
	d := &deskMock{idp: p}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /types", d.as(func(w http.ResponseWriter, _ *http.Request, _ persona) {
		writeJSON(w, http.StatusOK, obj{"revision": 1, "types": deskTypes})
	}))
	mux.HandleFunc("GET /tickets", d.as(func(w http.ResponseWriter, _ *http.Request, _ persona) {
		writeJSON(w, http.StatusOK, obj{"items": []obj{}, "total": 0, "limit": 50, "offset": 0})
	}))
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
