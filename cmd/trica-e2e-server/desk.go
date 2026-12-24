package main

import (
	"net/http"
	"slices"
	"strings"
)

// userCookie names the persona a browser test signs in as, on the fake identity provider.
const userCookie = "e2e_user"

// persona is somebody who may sign in to the fake provider. The console's tests sign in as
// the unnamed one, which has no right on the service desk, so that their pages do not change.
type persona struct {
	subject string
	actions []string
}

var personas = map[string]persona{
	"":       {subject: "e2e-user", actions: []string{"read", "propose", "approve"}},
	"alice":  {subject: "alice", actions: []string{"desk.use"}},
	"nobody": {subject: "nobody", actions: []string{}},
}

// caller is the persona of the request's bearer token; it answers 401 itself.
func caller(p *idp, w http.ResponseWriter, r *http.Request) (persona, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if ok {
		if token == pastedToken {
			return personas[""], true
		}
		if name, known := p.user(token); known {
			if who, known := personas[name]; known {
				return who, true
			}
		}
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	problem(w, http.StatusUnauthorized, "unauthenticated", "A valid bearer token is required")
	return persona{}, false
}

// meHandler is GET /me.
func meHandler(p *idp) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, ok := caller(p, w, r)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, obj{"subject": who.subject, "kind": "user", "actions": who.actions})
	})
}

func (p persona) may(action string) bool { return slices.Contains(p.actions, action) }
