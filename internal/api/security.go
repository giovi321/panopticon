package api

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// ContentSecurityPolicy is sent with every answer. The front end is served
// from this origin and loads nothing from elsewhere, so every source is
// 'self'. It is what makes card CSS safe to apply (decision 50): img-src and
// font-src keep url() in CSS on this server (or inline data: images and
// fonts), and connect-src keeps fetches and the event stream here.
// style-src allows inline styles: the card and dashboard CSS is applied in
// <style> elements and React sets style attributes.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self'; " +
	"object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

// securityHeaders sets the Content-Security-Policy and nosniff on every
// answer.
func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", ContentSecurityPolicy)
		hd.Set("X-Content-Type-Options", "nosniff")
		h.ServeHTTP(w, r)
	})
}

// crossOrigin rejects a mutating request that a browser marks as coming from
// another site (Sec-Fetch-Site, or an Origin that is not this host) with 403.
// A request that carries neither header, such as a script or curl, passes:
// it cannot be a forged browser form post. It covers every route, the sign-in
// form included. The origin of the configured public URL is trusted as well,
// because a reverse proxy may rewrite Host.
func (s *Server) crossOrigin(h http.Handler) http.Handler {
	var mu sync.Mutex
	byOrigin := map[string]http.Handler{}
	handlerFor := func(origin string) http.Handler {
		mu.Lock()
		defer mu.Unlock()
		if c, ok := byOrigin[origin]; ok {
			return c
		}
		p := http.NewCrossOriginProtection()
		if origin != "" {
			if err := p.AddTrustedOrigin(origin); err != nil {
				origin = ""
			}
		}
		c := p.Handler(h)
		byOrigin[origin] = c
		return c
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := ""
		if s.Config != nil {
			if u, err := url.Parse(s.Config.Get().Config.PublicURL); err == nil && u.Scheme != "" && u.Host != "" {
				origin = u.Scheme + "://" + u.Host
			}
		}
		handlerFor(origin).ServeHTTP(w, r)
	})
}

// jsonExempt lists the /api/ routes whose POST body need not be declared as
// JSON: the ingest webhook, the YAML config import, and the per-instance push
// and webhook routes (the sender chooses the content type).
func jsonExempt(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	if path == "/api/ingest" || path == "/api/config/import" {
		return true
	}
	// /api/integrations/{id}/push and /webhook, with exactly one segment for the id.
	if rest, ok := strings.CutPrefix(path, "/api/integrations/"); ok {
		for _, suffix := range []string{"/push", "/webhook"} {
			if id, ok := strings.CutSuffix(rest, suffix); ok && id != "" && !strings.Contains(id, "/") {
				return true
			}
		}
	}
	return false
}

// requireJSON answers 415 to a POST, PUT or PATCH under /api/ that has a body
// and no application/json content type. A request without a body (a bare
// action such as an acknowledge) needs no content type. A request with a
// Bearer authorization header is exempt: a browser never attaches one on its
// own, so the check adds nothing there, and existing senders keep working.
// Authentication itself still happens in the token layer.
func requireJSON(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			if strings.HasPrefix(r.URL.Path, "/api/") && !jsonExempt(r.Method, r.URL.Path) && r.ContentLength != 0 && !bearer(r) {
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || mt != "application/json" {
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusUnsupportedMediaType)
					w.Write([]byte(`{"error":"Content-Type must be application/json"}` + "\n"))
					return
				}
			}
		}
		h.ServeHTTP(w, r)
	})
}

// bearer reports whether the request carries a Bearer authorization header.
func bearer(r *http.Request) bool {
	// Same match as the token layers: the scheme is "Bearer " as written.
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
}
