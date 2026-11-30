package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

func TestSessionCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	expires := time.Date(2026, 6, 8, 0, 0, 0, 0, time.UTC)
	auth.SetSessionCookie(rec, "token123", expires)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("%d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != auth.CookieName || c.Value != "token123" || !c.HttpOnly || !c.Secure ||
		c.SameSite != http.SameSiteStrictMode || c.Path != "/" || !c.Expires.Equal(expires) {
		t.Errorf("cookie %+v is missing a security attribute", c)
	}

	rec = httptest.NewRecorder()
	auth.ClearSessionCookie(rec)
	if c := rec.Result().Cookies()[0]; c.MaxAge >= 0 || c.Value != "" {
		t.Errorf("cleared cookie %+v does not expire", c)
	}
}

func TestRequireUserAndAdmin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, adminToken, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	_, viewerToken, _ := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr)

	var seen auth.User
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			t.Error("no user in the request context")
		}
		if _, ok := auth.SessionFromContext(r.Context()); !ok {
			t.Error("no session in the request context")
		}
		seen = user
		w.WriteHeader(http.StatusTeapot)
	})

	tests := []struct {
		name    string
		handler http.Handler
		token   string
		want    int
		user    string
	}{
		{"user route, no cookie", f.svc.RequireUser(next), "", http.StatusUnauthorized, ""},
		{"user route, bad cookie", f.svc.RequireUser(next), "bogus", http.StatusUnauthorized, ""},
		{"user route, viewer", f.svc.RequireUser(next), viewerToken, http.StatusTeapot, "viewer"},
		{"user route, admin", f.svc.RequireUser(next), adminToken, http.StatusTeapot, "admin"},
		{"admin route, no cookie", f.svc.RequireAdmin(next), "", http.StatusUnauthorized, ""},
		{"admin route, viewer", f.svc.RequireAdmin(next), viewerToken, http.StatusForbidden, ""},
		{"admin route, admin", f.svc.RequireAdmin(next), adminToken, http.StatusTeapot, "admin"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			seen = auth.User{}
			req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
			if tc.token != "" {
				req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: tc.token})
			}
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status %d, want %d", rec.Code, tc.want)
			}
			if seen.Username != tc.user {
				t.Errorf("handler saw user %q, want %q", seen.Username, tc.user)
			}
		})
	}
}
