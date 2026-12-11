package api

import "net/http"

// ContentSecurityPolicy is sent with every answer. The front end is served
// from this origin and loads nothing from elsewhere, so every source is
// 'self'. It is what makes card CSS safe to apply (decision 50): img-src and
// font-src keep url() in CSS on this server (or inline data: images and
// fonts), and connect-src keeps fetches and the event stream here.
// style-src allows inline styles: the card and dashboard CSS is applied in
// <style> elements and React sets style attributes.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self'; " +
	"object-src 'none'; base-uri 'self'"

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
