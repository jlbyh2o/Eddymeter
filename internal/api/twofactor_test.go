package api

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// totp computes the RFC 6238 code an authenticator app would show.
func totp(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, uint64(at.Unix()/30))
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

type twoFactorFixture struct {
	clock  *testClock
	admin  *client
	viewer *client
}

func newTwoFactorFixture(t *testing.T, extra ...Option) *twoFactorFixture {
	t.Helper()
	clock := &testClock{t: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	h, _ := newTestHandlerWithClock(clock.now, nil, extra...)
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return &twoFactorFixture{clock: clock, admin: admin, viewer: viewer}
}

// enroll turns on two-factor for c's user and returns the key and the
// recovery codes.
func (f *twoFactorFixture) enroll(t *testing.T, c *client, password string) (string, []string) {
	t.Helper()
	rec := c.do(http.MethodPost, "/api/auth/two-factor/setup", "")
	expectStatus(t, rec, http.StatusOK)
	enrollment := decode[auth.Enrollment](t, rec)
	if enrollment.Secret == "" || !strings.HasPrefix(enrollment.URI, "otpauth://totp/") {
		t.Fatalf("enrollment = %+v", enrollment)
	}
	code := totp(t, enrollment.Secret, f.clock.now())
	expectStatus(t, c.do(http.MethodPost, "/api/auth/two-factor/enable",
		`{"password":"`+password+`","code":"000000"}`), http.StatusBadRequest)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/two-factor/enable",
		`{"password":"wrong password 1","code":"`+code+`"}`), http.StatusBadRequest)
	rec = c.do(http.MethodPost, "/api/auth/two-factor/enable", `{"password":"`+password+`","code":"`+code+`"}`)
	expectStatus(t, rec, http.StatusOK)
	codes := decode[recoveryCodesResponse](t, rec).RecoveryCodes
	if len(codes) != auth.RecoveryCodeCount {
		t.Fatalf("%d recovery codes", len(codes))
	}
	return enrollment.Secret, codes
}

func TestTwoFactorEnrollAndLogin(t *testing.T) {
	f := newTwoFactorFixture(t)

	rec := f.admin.do(http.MethodGet, "/api/auth/two-factor", "")
	expectStatus(t, rec, http.StatusOK)
	if status := decode[auth.TwoFactorStatus](t, rec); status.Enabled || status.Required {
		t.Fatalf("initial status = %+v", status)
	}
	secret, codes := f.enroll(t, f.admin, adminPassword)

	rec = f.admin.do(http.MethodGet, "/api/auth/me", "")
	expectStatus(t, rec, http.StatusOK)
	if me := decode[meResponse](t, rec); !me.TwoFactorEnabled || me.TwoFactorEnrollmentRequired {
		t.Errorf("me = %+v", me)
	}
	expectStatus(t, f.admin.do(http.MethodPost, "/api/auth/two-factor/setup", ""), http.StatusConflict)

	// The password alone does not start a session.
	c := &client{t: t, h: f.admin.h}
	rec = c.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"`+adminPassword+`"}`)
	expectStatus(t, rec, http.StatusOK)
	if !decode[twoFactorRequiredResponse](t, rec).TwoFactorRequired {
		t.Fatal("login did not ask for a code")
	}
	if c.session != "" || c.challenge == "" {
		t.Fatalf("session %q, challenge %q after the password step", c.session, c.challenge)
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.ChallengeCookieName &&
			(!cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/api/auth/login") {
			t.Errorf("challenge cookie %+v lacks security attributes", cookie)
		}
	}
	expectStatus(t, c.do(http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized)

	// The code used to enroll cannot be replayed.
	code := totp(t, secret, f.clock.now())
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"`+code+`"}`), http.StatusBadRequest)
	f.clock.advance(30 * time.Second)
	code = totp(t, secret, f.clock.now())
	rec = c.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"`+code+`"}`)
	expectStatus(t, rec, http.StatusOK)
	if c.session == "" || c.challenge != "" {
		t.Fatalf("session %q, challenge %q after the code", c.session, c.challenge)
	}
	expectStatus(t, c.do(http.MethodGet, "/api/auth/me", ""), http.StatusOK)

	// Without a challenge, a code is refused.
	anonymous := &client{t: t, h: f.admin.h}
	expectStatus(t, anonymous.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"`+code+`"}`), http.StatusUnauthorized)

	// A recovery code works once.
	r := &client{t: t, h: f.admin.h}
	r.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"`+adminPassword+`"}`)
	expectStatus(t, r.do(http.MethodPost, "/api/auth/login/two-factor", `{"recovery_code":"`+codes[0]+`"}`), http.StatusOK)
	r = &client{t: t, h: f.admin.h}
	r.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"`+adminPassword+`"}`)
	expectStatus(t, r.do(http.MethodPost, "/api/auth/login/two-factor", `{"recovery_code":"`+codes[0]+`"}`), http.StatusBadRequest)

	// Regenerating recovery codes and turning two-factor off need the
	// password.
	expectStatus(t, c.do(http.MethodPost, "/api/auth/two-factor/recovery-codes", `{"password":"wrong password 1"}`), http.StatusBadRequest)
	rec = c.do(http.MethodPost, "/api/auth/two-factor/recovery-codes", `{"password":"`+adminPassword+`"}`)
	expectStatus(t, rec, http.StatusOK)
	if fresh := decode[recoveryCodesResponse](t, rec).RecoveryCodes; len(fresh) != auth.RecoveryCodeCount {
		t.Errorf("%d new recovery codes", len(fresh))
	}
	expectStatus(t, c.do(http.MethodPost, "/api/auth/two-factor/disable", `{"password":"wrong password 1"}`), http.StatusBadRequest)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/two-factor/disable", `{"password":"`+adminPassword+`"}`), http.StatusNoContent)
	fresh := &client{t: t, h: f.admin.h}
	rec = fresh.do(http.MethodPost, "/api/auth/login", `{"username":"admin","password":"`+adminPassword+`"}`)
	expectStatus(t, rec, http.StatusOK)
	if fresh.session == "" {
		t.Error("no session after turning two-factor off")
	}
}

func TestTwoFactorCodeLockout(t *testing.T) {
	f := newTwoFactorFixture(t)
	secret, _ := f.enroll(t, f.viewer, viewerPassword)
	f.clock.advance(30 * time.Second)

	c := &client{t: t, h: f.viewer.h}
	c.do(http.MethodPost, "/api/auth/login", `{"username":"viewer","password":"`+viewerPassword+`"}`)
	for range auth.DefaultCodeLimit.FreeAttempts + 1 {
		expectStatus(t, c.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"000000"}`), http.StatusBadRequest)
	}
	rec := c.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"`+totp(t, secret, f.clock.now())+`"}`)
	expectStatus(t, rec, http.StatusTooManyRequests)
	if s, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || s < 1 {
		t.Errorf("Retry-After %q", rec.Header().Get("Retry-After"))
	}
}

func TestRequireTwoFactorForEveryone(t *testing.T) {
	f := newTwoFactorFixture(t)

	// Only admins change the policy, and only after enrolling themselves.
	expectStatus(t, f.viewer.do(http.MethodPut, "/api/auth/two-factor/policy", `{"required":true}`), http.StatusForbidden)
	expectStatus(t, f.admin.do(http.MethodPut, "/api/auth/two-factor/policy", `{"required":true}`), http.StatusConflict)
	expectStatus(t, f.admin.do(http.MethodPut, "/api/auth/two-factor/policy", `{}`), http.StatusBadRequest)
	f.enroll(t, f.admin, adminPassword)
	expectStatus(t, f.admin.do(http.MethodPut, "/api/auth/two-factor/policy", `{"required":true}`), http.StatusOK)

	// The viewer, signed in without two-factor, can reach only enrollment.
	rec := f.viewer.do(http.MethodPost, "/api/auth/password",
		`{"current_password":"`+viewerPassword+`","new_password":"a new password 1"}`)
	expectStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), `"code":"`+auth.EnrollmentRequiredCode+`"`) {
		t.Errorf("body %s lacks the enrollment code", rec.Body)
	}
	rec = f.viewer.do(http.MethodGet, "/api/auth/me", "")
	expectStatus(t, rec, http.StatusOK)
	if me := decode[meResponse](t, rec); !me.TwoFactorEnrollmentRequired {
		t.Error("me does not report the required enrollment")
	}
	rec = f.viewer.do(http.MethodGet, "/api/auth/two-factor", "")
	expectStatus(t, rec, http.StatusOK)
	if status := decode[auth.TwoFactorStatus](t, rec); !status.Required || status.Enabled {
		t.Errorf("status = %+v", status)
	}

	f.enroll(t, f.viewer, viewerPassword)
	rec = f.viewer.do(http.MethodGet, "/api/auth/me", "")
	if me := decode[meResponse](t, rec); me.TwoFactorEnrollmentRequired {
		t.Error("enrollment still required after enrolling")
	}
	expectStatus(t, f.viewer.do(http.MethodPost, "/api/auth/two-factor/disable", `{"password":"`+viewerPassword+`"}`), http.StatusConflict)

	// An admin resets the viewer's two-factor; they must enroll again.
	rec = f.admin.do(http.MethodGet, "/api/users", "")
	var viewerID int64
	for _, u := range decode[usersResponse](t, rec).Users {
		if u.Username == "viewer" {
			viewerID = u.ID
			if !u.TwoFactorEnabled {
				t.Error("the users list does not show two-factor for the viewer")
			}
		}
	}
	expectStatus(t, f.viewer.do(http.MethodDelete, "/api/users/"+strconv.FormatInt(viewerID, 10)+"/two-factor", ""), http.StatusForbidden)
	expectStatus(t, f.admin.do(http.MethodDelete, "/api/users/"+strconv.FormatInt(viewerID, 10)+"/two-factor", ""), http.StatusNoContent)
	expectStatus(t, f.admin.do(http.MethodDelete, "/api/users/99999/two-factor", ""), http.StatusNotFound)
	adminID := decode[usersResponse](t, f.admin.do(http.MethodGet, "/api/users", "")).Users[0].ID
	expectStatus(t, f.admin.do(http.MethodDelete, "/api/users/"+strconv.FormatInt(adminID, 10)+"/two-factor", ""), http.StatusConflict)

	// The reset signs the viewer out; at the next sign-in, the response
	// says they must enroll.
	expectStatus(t, f.viewer.do(http.MethodGet, "/api/auth/me", ""), http.StatusUnauthorized)
	rec = f.viewer.do(http.MethodPost, "/api/auth/login", `{"username":"viewer","password":"`+viewerPassword+`"}`)
	expectStatus(t, rec, http.StatusOK)
	if me := decode[meResponse](t, rec); !me.TwoFactorEnrollmentRequired || me.TwoFactorEnabled {
		t.Errorf("login after reset = %+v", me)
	}

	expectStatus(t, f.admin.do(http.MethodPut, "/api/auth/two-factor/policy", `{"required":false}`), http.StatusOK)
	expectStatus(t, f.viewer.do(http.MethodPost, "/api/auth/password",
		`{"current_password":"`+viewerPassword+`","new_password":"a new password 1"}`), http.StatusNoContent)
}
