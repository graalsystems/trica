package wiring

import (
	"net/http"

	"github.com/graalsystems/trica/internal/auth"
)

// refuseDeskTokens keeps a token of the desk scope out of next (ADR 0074): a software agent
// of the desk speaks to the desk's MCP endpoint and nowhere else. It goes inside limit,
// which has authenticated the request.
func refuseDeskTokens(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := auth.FromContext(r.Context()); ok && p.DeskAgent() {
			auth.RecordReason(r.Context(), "a desk token is for the desk's MCP endpoint only")
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"type":"about:blank","title":"Forbidden","status":403,"detail":"a desk token is for /mcp/desk only"}` + "\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allowMCPAudience marks the requests of the MCP endpoints, where a token of
// mcp.audiences is accepted (ADR 0083). Every other listener and path refuses it.
func allowMCPAudience(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(auth.AllowMCPAudience(r.Context())))
	})
}
