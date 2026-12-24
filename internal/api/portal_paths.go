package api

import (
	"net/http"
	"path"
	"slices"
	"strings"
)

// The portal listener (http.portal_addr, ADR 0079) serves the portal face of the server and
// nothing else. What that is, is declared here: in the product, not in the manifests of a
// deployment, and independent of the build tag that embeds the web UI.

// PortalPathList is the contract of the portal listener with what stands in front of it: a
// request is for the portal when its path is in Exact, or starts with a Prefix, and does not
// start with a DenyPrefix. `trica desk paths --json` prints it.
type PortalPathList struct {
	Exact      []string `json:"exact"`
	Prefix     []string `json:"prefix"`
	DenyPrefix []string `json:"deny_prefix"`
}

// PortalPaths returns the declared list. The API paths are those of the routes marked
// Portal (a test keeps the two in step); the others are the files and pages of the web UI
// the portal needs.
func PortalPaths() PortalPathList {
	return PortalPathList{
		Exact:      []string{"/", "/portal", "/oidc/callback", "/ui-config.json", "/favicon.svg", Prefix + "/me"},
		Prefix:     []string{"/portal/", "/assets/", "/theme/", Prefix + "/desk/"},
		DenyPrefix: []string{Prefix + "/desk/admin/"},
	}
}

// Allows says whether a decoded request path is on the list. A path that is not canonical
// ("//x", "/assets/../metrics") is not: what would clean it could lead outside the list.
func (l PortalPathList) Allows(p string) bool {
	clean := path.Clean(p)
	if !strings.HasPrefix(p, "/") || (p != clean && (clean == "/" || p != clean+"/")) {
		return false
	}
	for _, d := range l.DenyPrefix {
		if strings.HasPrefix(p, d) || p == strings.TrimSuffix(d, "/") {
			return false
		}
	}
	return slices.Contains(l.Exact, p) || slices.ContainsFunc(l.Prefix, func(pre string) bool { return strings.HasPrefix(p, pre) })
}

// PortalHandler serves the routes marked Portal and answers 404 to everything else,
// whatever the method. The Server it is built from decides who may authenticate: the portal
// listener is given one whose Authorizer takes no API token.
func (s *Server) PortalHandler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes {
		if rt.Portal {
			mux.Handle(rt.Method+" "+Prefix+rt.Path, s.wrap(rt))
		}
	}
	// "/" takes every method, so the mux never answers 405 here.
	mux.HandleFunc("/", portalNotFound)
	return s.middleware(mux)
}

// PortalGate is the whole portal listener: a path off the list is a 404, the API paths go to
// apiHandler, and the others, read only, to webHandler (nil when the web UI is disabled).
func PortalGate(apiHandler, webHandler http.Handler) http.Handler {
	list := PortalPaths()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !list.Allows(r.URL.Path):
			portalNotFound(w, r)
		case strings.HasPrefix(r.URL.Path, Prefix+"/"):
			apiHandler.ServeHTTP(w, r)
		case webHandler == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead):
			portalNotFound(w, r)
		default:
			webHandler.ServeHTTP(w, r)
		}
	})
}

func portalNotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeProblem(w, r, notFound("no such endpoint: %s", r.URL.Path))
}
