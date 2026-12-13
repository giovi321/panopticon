package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/giovi321/panopticon/internal/auth"
)

// Principal methods that are not people: a token for /mcp and a sender token
// for the maintenance switch, the metrics read and the integration push.
const (
	methodMCP    = "mcp"
	methodSender = "sender"
)

// adminOnly reports whether path is one only an admin may use, for every
// method. /api/me and /api/me/* are not on the list: they are open to every
// signed-in user.
func adminOnly(path string) bool {
	for _, p := range []string{"/api/users", "/api/config", "/api/ai", "/api/data", "/api/auth", "/api/mcp/tokens"} {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return path == "/api/integrations/export" || path == "/api/integrations/secret-refs"
}

// viewerWrite lists the writes a viewer keeps: changing the own password,
// managing the own sessions, signing out, and saving the own preferences
// (the handler keys them by the signed-in name).
func viewerWrite(method, path string) bool {
	switch {
	case method == http.MethodPost && path == "/api/me/password":
		return true
	case method == http.MethodDelete && path == "/api/me/sessions":
		return true
	case strings.HasPrefix(path, "/api/me/sessions/"):
		return true
	case (method == http.MethodPut || method == http.MethodDelete) && strings.HasPrefix(path, "/api/prefs/"):
		return true
	case method == http.MethodPost && path == "/auth/logout":
		return true
	}
	return false
}

// RequireRole reports whether the principal may send method to path. Admins
// may do everything. A viewer may read (GET and HEAD) outside the admin-only
// paths, change the own password and manage the own sessions. An MCP token
// reaches /mcp and nothing else; a sender token reaches only its three
// routes.
func RequireRole(p auth.Principal, method, path string) bool {
	switch p.Method {
	case methodMCP:
		return path == "/mcp"
	case methodSender:
		return senderPath(method, path)
	}
	switch p.Role {
	case "admin":
		return true
	case "viewer":
		if adminOnly(path) {
			return false
		}
		if method == http.MethodGet || method == http.MethodHead {
			return true
		}
		return viewerWrite(method, path)
	}
	return false
}

func senderPath(method, path string) bool {
	if path == "/api/maintenance/switch" || (path == "/metrics" && method == http.MethodGet) {
		return true
	}
	return isPushPath(&http.Request{Method: method, URL: &url.URL{Path: path}})
}

// principalOf names who a request is for. ok is false for a request that
// carries no identity: a public path, which the sign-in layer already let
// through, or a server without sign-in.
func principalOf(r *http.Request) (auth.Principal, bool) {
	if p, ok := auth.PrincipalFrom(r.Context()); ok {
		return p, true
	}
	u := auth.UserFrom(r.Context())
	if u == nil {
		return auth.Principal{}, false
	}
	switch {
	case u.Method == "token" && strings.HasPrefix(u.Name, "sender:"):
		return auth.Principal{Name: u.Name, Method: methodSender}, true
	case u.Method == "token":
		return auth.Principal{Name: u.Name, Method: methodMCP}, true
	case u.Method == "none":
		// Sign-in is off (loopback only): the anonymous user keeps what it
		// could do before roles existed.
		return auth.Principal{Name: u.Name, Role: "admin", Method: "none"}, true
	}
	return auth.Principal{Name: u.Name, Method: u.Method}, true
}

// roleGuard applies RequireRole to every request that has an identity: 401
// for a token on a route it may not use, 403 for a person.
func roleGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalOf(r)
		if !ok || RequireRole(p, r.Method, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if p.Method == methodMCP || p.Method == methodSender {
			w.Header().Set("WWW-Authenticate", `Bearer realm="panopticon"`)
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintln(w, `{"error":"this token does not reach this route"}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintln(w, `{"error":"this needs an admin"}`)
	})
}
