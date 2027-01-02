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
	Exact  []string `json:"exact"`
	Prefix []string `json:"prefix"`
	// Template entries have {name} segments, each standing for one non-empty segment
	// (the paths of the inventory, ADR 0085).
	Template   []string `json:"template"`
	DenyPrefix []string `json:"deny_prefix"`
}

// PortalPaths returns the declared list. The API paths are those of the routes marked
// Portal (a test keeps the two in step); the others are the files and pages of the web UI
// the portal needs.
func PortalPaths() PortalPathList {
	return PortalPathList{
		Exact: []string{"/", "/portal", "/oidc/callback", "/ui-config.json", "/favicon.svg", Prefix + "/me",
			Prefix + "/schema", Prefix + "/objects", Prefix + "/relations", Prefix + "/search", Prefix + "/topology/map",
			Prefix + "/applications/map", Prefix + "/impact"},
		Prefix: []string{"/portal/", "/assets/", "/theme/", Prefix + "/desk/"},
		Template: []string{Prefix + "/schema/types/{type}", Prefix + "/objects/{id}", Prefix + "/objects/{id}/provenance",
			Prefix + "/objects/{id}/history", Prefix + "/objects/{id}/series", Prefix + "/objects/{id}/series/keys",
			Prefix + "/objects/{id}/relations", Prefix + "/objects/{id}/placement-history", Prefix + "/objects/{id}/faces",
			Prefix + "/objects/{id}/airflow", Prefix + "/objects/{id}/timeline", Prefix + "/racks/{id}/contents",
			Prefix + "/racks/{id}/removed", Prefix + "/device-types/{slug}/{face}"},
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
	if slices.ContainsFunc(l.Template, func(t string) bool { return pathMatches(t, p) }) {
		return true
	}
	return slices.Contains(l.Exact, p) || slices.ContainsFunc(l.Prefix, func(pre string) bool { return strings.HasPrefix(p, pre) })
}

// PortalHandler serves the routes marked Portal and answers 404 to everything else,
// whatever the method. The Server it is built from decides who may authenticate: the portal
// listener is given one whose Authorizer takes no API token.
func (s *Server) PortalHandler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes {
		switch {
		case rt.Inventory && s.inv != nil:
			mux.Handle(rt.Method+" "+Prefix+rt.Path, s.wrap(s.publicRoute(rt)))
		case rt.Inventory:
			// Not configured: the path is on the declared list, and not served (404).
		case rt.Portal:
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

// PortalSecurity sets the headers of a site on the public Internet (ADR 0085) on every answer
// of the portal listener: the API's, the page's and the 404s. csp is the content security
// policy; the web handler sets its own over it, with the same origins, and the files of a theme
// their stricter one. An answer of /api/ is never kept by a shared cache and varies with the
// credential.
func PortalSecurity(csp string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		if strings.HasPrefix(r.URL.Path, Prefix+"/") {
			h.Set("Cache-Control", "no-store")
			h.Add("Vary", "Authorization")
		}
		next.ServeHTTP(w, r)
	})
}
