package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlayerContentSecurityPolicy(t *testing.T) {
	r := httptest.NewRecorder()
	securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(r, httptest.NewRequest("GET", "/", nil))
	policy := r.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"media-src 'self' blob:", "worker-src 'self' blob:", "img-src 'self' data: blob:", "connect-src 'self'"} {
		if !strings.Contains(policy, directive) {
			t.Errorf("player policy missing %q: %s", directive, policy)
		}
	}
	if strings.Contains(policy, "https:") {
		t.Fatal("external image servers must not be allowed")
	}
}
