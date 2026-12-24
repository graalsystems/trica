//go:build webui

package web_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/web"
)

// The portal listener in front of the real build (ADR 0079): the page and everything it
// loads are on the declared list, and nothing else of the console's files is.
func TestBuiltUIBehindThePortalGate(t *testing.T) {
	h, err := web.Default()
	if err != nil {
		t.Fatal(err)
	}
	gate := api.PortalGate(http.NotFoundHandler(), h)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		gate.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	shell := get("/portal")
	if shell.Code != http.StatusOK || !strings.Contains(shell.Body.String(), "<div id=\"root\">") {
		t.Fatalf("GET /portal: %d %s", shell.Code, shell.Body)
	}
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]*)"`).FindAllStringSubmatch(shell.Body.String(), -1)
	if len(refs) == 0 {
		t.Fatal("the built page loads nothing")
	}
	for _, m := range refs {
		if w := get(m[1]); w.Code != http.StatusOK {
			t.Errorf("the page loads %s, the portal answers %d", m[1], w.Code)
		}
	}

	// A file of the build is either one the portal serves or one it keeps to the console.
	// A new public file has to be put on one side here.
	err = fs.WalkDir(builtFS(t), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch {
		case name == "index.html": // served at "/" and on the portal's client routes
		case name == "favicon.svg" || strings.HasPrefix(name, "assets/"):
			if w := get("/" + name); w.Code != http.StatusOK {
				t.Errorf("/%s: %d", name, w.Code)
			}
		case strings.HasPrefix(name, "topology-icons/"): // the console's topology map
			if w := get("/" + name); w.Code != http.StatusNotFound {
				t.Errorf("/%s is served on the portal: %d", name, w.Code)
			}
		default:
			t.Errorf("/%s is new in the build: does the portal serve it?", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The console's client routes have no extension: the web handler alone would answer
	// them with the shell.
	for _, p := range []string{"/objects", "/objects/4", "/topology", "/index.html", "/logo"} {
		if w := get(p); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, w.Code)
		}
	}
}
