package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

const (
	adminPassword  = "admin password 1"
	viewerPassword = "viewer password 1"
)

// client sends requests to the handler the way the web UI does, keeping the
// session cookie it is given.
type client struct {
	t       *testing.T
	h       http.Handler
	session string
	// challenge is the two-factor challenge cookie.
	challenge string
}

func (c *client) do(method, target, body string, header ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	req.RemoteAddr = "192.0.2.10:50000"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if c.session != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: c.session})
	}
	if c.challenge != "" && strings.HasPrefix(target, "/api/auth/login") {
		req.AddCookie(&http.Cookie{Name: auth.ChallengeCookieName, Value: c.challenge})
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		switch cookie.Name {
		case auth.CookieName:
			c.session = cookie.Value
		case auth.ChallengeCookieName:
			c.challenge = cookie.Value
		}
	}
	return rec
}

func expectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d; body %s", rec.Code, want, rec.Body.String())
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(rec.Body).Decode(&v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

// setup creates the first admin and a viewer and returns a signed-in client
// for each.
func setup(t *testing.T) (admin, viewer *client) {
	t.Helper()
	h, _ := newTestHandlerWithAuth(nil)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer
}

func TestSetupEndpoints(t *testing.T) {
	h, _ := newTestHandlerWithAuth(nil)
	c := &client{t: t, h: h}

	rec := c.do(http.MethodGet, "/api/setup/status", "")
	expectStatus(t, rec, http.StatusOK)
	if !decode[setupStatusResponse](t, rec).NeedsSetup {
		t.Fatal("needs_setup is false on a fresh install")
	}

	expectStatus(t, c.do(http.MethodPost, "/api/setup/admin", `{"username":"admin","password":"short"}`), http.StatusBadRequest)

	rec = c.do(http.MethodPost, "/api/setup/admin", `{"username":"admin","password":"`+adminPassword+`","role":"viewer"}`)
	expectStatus(t, rec, http.StatusCreated)
	if user := decode[auth.User](t, rec); user.Role != auth.RoleAdmin {
		t.Errorf("first user role %q, want admin", user.Role)
	}
	if c.session == "" {
		t.Fatal("setup did not sign the admin in")
	}
	expectStatus(t, c.do(http.MethodGet, "/api/auth/me", ""), http.StatusOK)

	rec = c.do(http.MethodGet, "/api/setup/status", "")
	if decode[setupStatusResponse](t, rec).NeedsSetup {
		t.Error("needs_setup is still true")
	}
	other := &client{t: t, h: h}
	expectStatus(t, other.do(http.MethodPost, "/api/setup/admin", `{"username":"evil","password":"`+adminPassword+`"}`), http.StatusConflict)
}

func TestLoginLogoutAndMe(t *testing.T) {
	admin, _ := setup(t)
	c := &client{t: t, h: admin.h}

	expectStatus(t, c.do(http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"wrong password"}`), http.StatusUnauthorized)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login", `{"username":"nobody","password":"wrong password"}`), http.StatusUnauthorized)

	rec := c.do(http.MethodPost, "/api/auth/login", `{"username":"Admin","password":"`+adminPassword+`"}`)
	expectStatus(t, rec, http.StatusOK)
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("session cookie %+v lacks security attributes", cookie)
	}

	rec = c.do(http.MethodGet, "/api/auth/me", "")
	expectStatus(t, rec, http.StatusOK)
	if me := decode[auth.User](t, rec); me.Username != "admin" || me.DisplayName != "Admin" {
		t.Errorf("me = %+v", me)
	}

	token := c.session
	rec = c.do(http.MethodPost, "/api/auth/logout", "")
	if cookies := rec.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Errorf("logout cookies %+v, want the session cookie cleared", cookies)
	}
	expectStatus(t, rec, http.StatusNoContent)
	if c.session != "" {
		t.Error("logout did not clear the cookie")
	}
	c.session = token
	expectStatus(t, c.do(http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized)
}

func TestLoginRateLimit(t *testing.T) {
	admin, _ := setup(t)
	c := &client{t: t, h: admin.h}
	var rec *httptest.ResponseRecorder
	for range auth.DefaultUserLimit.FreeAttempts + 2 {
		rec = c.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"wrong password"}`)
	}
	expectStatus(t, rec, http.StatusTooManyRequests)
	if s, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || s < 1 {
		t.Errorf("Retry-After %q, want a positive number of seconds", rec.Header().Get("Retry-After"))
	}
}

func TestChangePassword(t *testing.T) {
	_, viewer := setup(t)
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/password",
		`{"current_password":"wrong password","new_password":"a new password 1"}`), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/password",
		`{"current_password":"`+viewerPassword+`","new_password":"short"}`), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/password",
		`{"current_password":"`+viewerPassword+`","new_password":"a new password 1"}`), http.StatusNoContent)
	expectStatus(t, viewer.do(http.MethodGet, "/api/auth/me", ""), http.StatusOK)

	fresh := &client{t: t, h: viewer.h}
	expectStatus(t, fresh.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"a new password 1"}`), http.StatusOK)
}

func TestUserManagementRequiresAdmin(t *testing.T) {
	_, viewer := setup(t)
	anonymous := &client{t: t, h: viewer.h}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/users", ""},
		{http.MethodPost, "/api/users", `{"username":"x","password":"long enough pass","role":"admin"}`},
		{http.MethodPatch, "/api/users/1", `{"role":"viewer"}`},
		{http.MethodDelete, "/api/users/1", ""},
		{http.MethodPost, "/api/users/1/password", `{"password":"long enough pass"}`},
	} {
		expectStatus(t, viewer.do(tc.method, tc.path, tc.body), http.StatusForbidden)
		expectStatus(t, anonymous.do(tc.method, tc.path, tc.body), http.StatusUnauthorized)
	}
}

func TestUserManagement(t *testing.T) {
	admin, viewer := setup(t)

	rec := admin.do(http.MethodGet, "/api/users", "")
	expectStatus(t, rec, http.StatusOK)
	users := decode[usersResponse](t, rec).Users
	if len(users) != 2 {
		t.Fatalf("users = %+v, want 2", users)
	}
	adminID := strconv.FormatInt(users[0].ID, 10)
	viewerID := strconv.FormatInt(users[1].ID, 10)

	expectStatus(t, admin.do(http.MethodPost, "/api/users", `{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusConflict)
	expectStatus(t, admin.do(http.MethodPost, "/api/users", `{"username":"bad name","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPost, "/api/users", `{"username":"x","password":"`+viewerPassword+`","role":"owner"}`), http.StatusBadRequest)

	expectStatus(t, admin.do(http.MethodPatch, "/api/users/"+adminID, `{"role":"viewer"}`), http.StatusConflict)
	expectStatus(t, admin.do(http.MethodDelete, "/api/users/"+adminID, ""), http.StatusConflict)
	expectStatus(t, admin.do(http.MethodPatch, "/api/users/999", `{"role":"viewer"}`), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodPatch, "/api/users/abc", `{"role":"viewer"}`), http.StatusNotFound)

	rec = admin.do(http.MethodPatch, "/api/users/"+viewerID, `{"display_name":"Vera","role":"admin"}`)
	expectStatus(t, rec, http.StatusOK)
	if u := decode[auth.User](t, rec); u.DisplayName != "Vera" || u.Role != auth.RoleAdmin {
		t.Errorf("updated user %+v", u)
	}
	// The role change applies to the viewer's existing session at once.
	expectStatus(t, viewer.do(http.MethodGet, "/api/users", ""), http.StatusOK)

	expectStatus(t, admin.do(http.MethodPost, "/api/users/"+viewerID+"/password", `{"password":"short"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPost, "/api/users/"+viewerID+"/password", `{"password":"reset password 1"}`), http.StatusNoContent)
	expectStatus(t, viewer.do(http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized)
	expectStatus(t, admin.do(http.MethodGet, "/api/auth/me", ""), http.StatusOK)

	expectStatus(t, admin.do(http.MethodDelete, "/api/users/"+viewerID, ""), http.StatusNoContent)
	expectStatus(t, admin.do(http.MethodDelete, "/api/users/"+viewerID, ""), http.StatusNotFound)
}

func TestCrossOriginRequestsAreRejected(t *testing.T) {
	admin, _ := setup(t)
	body := `{"username":"new","password":"` + viewerPassword + `","role":"admin"}`

	expectStatus(t, admin.do(http.MethodPost, "/api/users", body, "Sec-Fetch-Site", "cross-site"), http.StatusForbidden)
	expectStatus(t, admin.do(http.MethodPost, "/api/users", body,
		"Sec-Fetch-Site", "", "Origin", "https://evil.example"), http.StatusForbidden)
	expectStatus(t, admin.do(http.MethodPost, "/api/auth/logout", "", "Sec-Fetch-Site", "same-site"), http.StatusForbidden)
	// Safe methods are not affected.
	expectStatus(t, admin.do(http.MethodGet, "/api/users", "", "Sec-Fetch-Site", "cross-site"), http.StatusOK)
	// Same-origin requests are allowed.
	expectStatus(t, admin.do(http.MethodPost, "/api/users", body,
		"Sec-Fetch-Site", "", "Origin", "http://example.com"), http.StatusCreated)
}

func TestRequestBodiesMustBeJSON(t *testing.T) {
	h, _ := newTestHandlerWithAuth(nil)
	c := &client{t: t, h: h}
	// A cross-site HTML form can send text/plain or form-encoded bodies,
	// never application/json.
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded"} {
		rec := c.do(http.MethodPost, "/api/auth/login", `{"username":"a","password":"b"}`, "Content-Type", ct)
		expectStatus(t, rec, http.StatusUnsupportedMediaType)
	}
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login", `{not json`), http.StatusBadRequest)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login", `{"username":"a","password":"b"}`,
		"Content-Type", "application/json; charset=utf-8"), http.StatusUnauthorized)
}

func TestHealthIsPublic(t *testing.T) {
	h, _ := newTestHandlerWithAuth(nil)
	c := &client{t: t, h: h}
	expectStatus(t, c.do(http.MethodGet, "/api/health", ""), http.StatusOK)
}
