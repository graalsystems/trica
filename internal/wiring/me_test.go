package wiring

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/reconcile"
	"github.com/graalsystems/trica/internal/schema"
)

// With the real authorizer, a person no role covers learns who they are and
// that they hold nothing, and still opens nothing else.
func TestMeAnswersACallerWithoutAnyRole(t *testing.T) {
	st := unreachableStore(t) // neither route may need the database here
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	pol, err := auth.ParsePolicy(strings.NewReader("roles: {device-reader: {actions: [read], types: [device]}}"))
	if err != nil {
		t.Fatal(err)
	}
	a := &Authorizer{Auth: &auth.Authenticator{Policy: pol, Logger: quiet}, Policy: pol}
	srv, err := api.New(api.Config{Engine: &reconcile.Engine{Store: st, Schema: schema.Builtin}, Authorizer: a,
		Auditor: &api.MemoryAuditor{}, Logger: quiet, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string, roles ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r = r.WithContext(auth.WithPrincipal(r.Context(), &auth.Principal{Subject: "user:abc", Kind: auth.KindUser, Groups: []string{"unmapped"}, Roles: roles}))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}
	if w := get("/api/v1/me"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"actions":[]`) {
		t.Fatalf("/me: %d %s", w.Code, w.Body)
	}
	if w := get("/api/v1/objects"); w.Code != http.StatusForbidden {
		t.Fatalf("/objects: %d %s", w.Code, w.Body)
	}
	// A role limited to a type holds nothing globally: it is answered too.
	if w := get("/api/v1/me", "device-reader"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"actions":[]`) {
		t.Fatalf("/me, restricted: %d %s", w.Code, w.Body)
	}
}
