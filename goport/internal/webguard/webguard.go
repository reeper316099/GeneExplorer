// Package webguard holds the page security rules: the Content-Security-Policy (sent as a header on
// every app response and also written into index.html) and the extra response headers.
package webguard

import (
	"net/http"
	"strings"
)

// CSP allows nothing remote, no eval, and no inline scripts. Same policy as the Electron app.
var CSP = strings.Join([]string{
	"default-src 'self'",
	"script-src 'self'",
	"style-src 'self'",
	"style-src-attr 'unsafe-inline'", // 3Dmol and SVG set style attributes; scripts stay locked down
	"img-src 'self' data: blob:",
	"connect-src 'self'", // the UI makes NO network requests; data comes through the Go bridge
	"worker-src 'self'",
	"object-src 'none'",
	"base-uri 'none'",
	"form-action 'none'",
	"frame-ancestors 'none'",
}, "; ")

// MetaCSP is the policy without frame-ancestors, which browsers ignore in a <meta> tag.
func MetaCSP() string {
	parts := strings.Split(CSP, "; ")
	kept := parts[:0]
	for _, p := range parts {
		if !strings.HasPrefix(p, "frame-ancestors") {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "; ")
}

// Middleware adds the security headers to every response from the app's asset server.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", CSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
