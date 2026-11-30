package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRedirectToHTTPS(t *testing.T) {
	tests := []struct {
		port, host, target, want string
	}{
		{"8443", "flowalyzer.example:8080", "/explore?range=1h", "https://flowalyzer.example:8443/explore?range=1h"},
		{"8443", "flowalyzer.example", "/", "https://flowalyzer.example:8443/"},
		{"8443", "192.0.2.5:8080", "/api/health", "https://192.0.2.5:8443/api/health"},
		{"8443", "[2001:db8::5]:8080", "/", "https://[2001:db8::5]:8443/"},
		{"8443", "[2001:db8::5]", "/", "https://[2001:db8::5]:8443/"},
		{"443", "flowalyzer.example:80", "/a", "https://flowalyzer.example/a"},
		{"443", "[2001:db8::5]:80", "/a", "https://[2001:db8::5]/a"},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(http.MethodPost, tc.target, nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		RedirectToHTTPS(tc.port).ServeHTTP(rec, req)
		if rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("%s%s: status %d, want 307", tc.host, tc.target, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != tc.want {
			t.Errorf("%s%s: Location %q, want %q", tc.host, tc.target, got, tc.want)
		}
	}
}

func TestRedirectRejectsBadHosts(t *testing.T) {
	for _, host := range []string{"", "evil.example/path", "user@evil.example", "a b", "[fe80::1%eth0]:8080"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		RedirectToHTTPS("8443").ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("Host %q: status %d, want 400 (Location %q)", host, rec.Code, rec.Header().Get("Location"))
		}
	}
}
