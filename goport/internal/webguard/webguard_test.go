package webguard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeadersOnEveryResponse(t *testing.T) {
	h := Middleware(http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/missing", nil))
	if rec.Header().Get("Content-Security-Policy") != CSP || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%v", rec.Header())
	}
}

func TestPolicyRules(t *testing.T) {
	for _, must := range []string{"script-src 'self'", "connect-src 'self'", "object-src 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(CSP, must) {
			t.Errorf("missing %q", must)
		}
	}
	for _, never := range []string{"unsafe-eval", "http:", "https:", "*"} {
		if strings.Contains(CSP, never) {
			t.Errorf("policy allows %q", never)
		}
	}
	if strings.Contains(MetaCSP(), "frame-ancestors") || !strings.Contains(MetaCSP(), "script-src 'self'") {
		t.Errorf("meta policy %q", MetaCSP())
	}
}
