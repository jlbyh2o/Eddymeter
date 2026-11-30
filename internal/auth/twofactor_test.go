package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/auth/authtest"
)

// enroll turns on two-factor for username and returns its TOTP key and
// recovery codes. It advances the clock past the step of the code it used,
// so the next code is accepted.
func (f *fixture) enroll(t *testing.T, username string) (string, []string) {
	t.Helper()
	ctx := context.Background()
	user, _, err := f.store.UserByUsername(ctx, username)
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := f.svc.BeginEnrollment(ctx, user.ID)
	if err != nil {
		t.Fatalf("BeginEnrollment: %v", err)
	}
	password := map[string]string{"admin": adminPassword, "viewer": viewerPassword}[username]
	codes, err := f.svc.ConfirmEnrollment(ctx, user.ID, password, auth.TOTPCodeAt(enrollment.Secret, f.clock.Now()), nil)
	if err != nil {
		t.Fatalf("ConfirmEnrollment: %v", err)
	}
	f.clock.Advance(30 * time.Second)
	return enrollment.Secret, codes
}

// passwordStep signs in with a password and returns the challenge for the
// second factor.
func (f *fixture) passwordStep(t *testing.T, username, password string) string {
	t.Helper()
	_, token, err := f.svc.Login(context.Background(), username, password, clientAddr)
	challenge, ok := errors.AsType[*auth.TwoFactorRequiredError](err)
	if !ok {
		t.Fatalf("Login = %q, %v; want *TwoFactorRequiredError", token, err)
	}
	if token != "" {
		t.Fatal("Login returned a session token before the second factor")
	}
	return challenge.Challenge
}

func TestEnrollment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, adminToken, err := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, otherToken, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	_, keep, err := f.svc.Authenticate(ctx, adminToken)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ConfirmEnrollment(ctx, f.admin.ID, adminPassword, "123456", keep.TokenHash); !errors.Is(err, auth.ErrNoEnrollment) {
		t.Errorf("ConfirmEnrollment before BeginEnrollment: %v, want ErrNoEnrollment", err)
	}

	enrollment, err := f.svc.BeginEnrollment(ctx, f.admin.ID)
	if err != nil {
		t.Fatalf("BeginEnrollment: %v", err)
	}
	if len(enrollment.Secret) != 32 || !strings.HasPrefix(enrollment.URI, "otpauth://totp/Flowalyzer:admin?") ||
		!strings.Contains(enrollment.URI, "secret="+enrollment.Secret) {
		t.Errorf("enrollment = %+v", enrollment)
	}
	status, err := f.svc.TwoFactorStatus(ctx, f.admin.ID)
	if err != nil || status.Enabled {
		t.Fatalf("status before confirming = %+v, %v", status, err)
	}

	// The key is encrypted at rest.
	tf, _ := f.store.TwoFactor(ctx, f.admin.ID)
	if tf.PendingSecret == nil || strings.Contains(string(tf.PendingSecret), enrollment.Secret) {
		t.Errorf("pending key stored as %q", tf.PendingSecret)
	}

	code := auth.TOTPCodeAt(enrollment.Secret, f.clock.Now())
	// The password is required, so a stolen session cannot add its own
	// authenticator.
	if _, err := f.svc.ConfirmEnrollment(ctx, f.admin.ID, "wrong password 1", code, keep.TokenHash); !errors.Is(err, auth.ErrWrongPassword) {
		t.Errorf("ConfirmEnrollment(wrong password): %v, want ErrWrongPassword", err)
	}
	if _, err := f.svc.ConfirmEnrollment(ctx, f.admin.ID, adminPassword, "000000", keep.TokenHash); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("ConfirmEnrollment(wrong code): %v, want ErrInvalidCode", err)
	}
	codes, err := f.svc.ConfirmEnrollment(ctx, f.admin.ID, adminPassword, code, keep.TokenHash)
	if err != nil {
		t.Fatalf("ConfirmEnrollment: %v", err)
	}
	if len(codes) != auth.RecoveryCodeCount {
		t.Errorf("%d recovery codes, want %d", len(codes), auth.RecoveryCodeCount)
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 19 || strings.Count(c, "-") != 3 || seen[c] {
			t.Errorf("recovery code %q is malformed or repeated", c)
		}
		seen[c] = true
	}

	status, err = f.svc.TwoFactorStatus(ctx, f.admin.ID)
	if err != nil || !status.Enabled || status.RecoveryCodesLeft != auth.RecoveryCodeCount {
		t.Errorf("status = %+v, %v", status, err)
	}
	if user, _, _ := f.store.UserByID(ctx, f.admin.ID); !user.TwoFactorEnabled {
		t.Error("user does not report two-factor as enabled")
	}

	// Turning two-factor on ends other sessions but keeps the current one.
	if _, _, err := f.svc.Authenticate(ctx, adminToken); err != nil {
		t.Errorf("current session ended: %v", err)
	}
	if _, _, err := f.svc.Authenticate(ctx, otherToken); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("other session: %v, want ErrNoSession", err)
	}

	if _, err := f.svc.BeginEnrollment(ctx, f.admin.ID); !errors.Is(err, auth.ErrTwoFactorEnabled) {
		t.Errorf("BeginEnrollment when enabled: %v, want ErrTwoFactorEnabled", err)
	}
	if _, err := f.svc.ConfirmEnrollment(ctx, f.admin.ID, adminPassword, code, nil); !errors.Is(err, auth.ErrTwoFactorEnabled) {
		t.Errorf("ConfirmEnrollment when enabled: %v, want ErrTwoFactorEnabled", err)
	}
}

func TestLoginWithCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	secret, _ := f.enroll(t, "viewer")

	if _, _, err := f.svc.Login(ctx, "viewer", "wrong password 1", clientAddr); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("Login(wrong password): %v", err)
	}
	challenge := f.passwordStep(t, "viewer", viewerPassword)

	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: "000000"}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("wrong code: %v, want ErrInvalidCode", err)
	}
	if _, _, err := f.svc.LoginTwoFactor(ctx, "bogus", auth.SecondFactor{Code: "000000"}, clientAddr); !errors.Is(err, auth.ErrChallengeExpired) {
		t.Errorf("unknown challenge: %v, want ErrChallengeExpired", err)
	}

	code := auth.TOTPCodeAt(secret, f.clock.Now())
	user, token, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code[:3] + " " + code[3:]}, clientAddr)
	if err != nil {
		t.Fatalf("LoginTwoFactor: %v", err)
	}
	if user.Username != "viewer" || user.LastLoginAt == nil {
		t.Errorf("user = %+v", user)
	}
	if _, _, err := f.svc.Authenticate(ctx, token); err != nil {
		t.Errorf("session from LoginTwoFactor does not work: %v", err)
	}

	// A challenge works only once.
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr); !errors.Is(err, auth.ErrChallengeExpired) {
		t.Errorf("reused challenge: %v, want ErrChallengeExpired", err)
	}

	// A challenge expires.
	challenge = f.passwordStep(t, "viewer", viewerPassword)
	f.clock.Advance(auth.ChallengeTimeout)
	code = auth.TOTPCodeAt(secret, f.clock.Now())
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr); !errors.Is(err, auth.ErrChallengeExpired) {
		t.Errorf("expired challenge: %v, want ErrChallengeExpired", err)
	}
}

func TestCodeReplayRejected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	secret, _ := f.enroll(t, "viewer")

	code := auth.TOTPCodeAt(secret, f.clock.Now())
	challenge := f.passwordStep(t, "viewer", viewerPassword)
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr); err != nil {
		t.Fatalf("first use: %v", err)
	}

	// The same code, still inside its time step, is rejected.
	f.clock.Advance(5 * time.Second)
	challenge = f.passwordStep(t, "viewer", viewerPassword)
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Fatalf("replayed code: %v, want ErrInvalidCode", err)
	}
	// The next step's code works with the same challenge.
	f.clock.Advance(30 * time.Second)
	next := auth.TOTPCodeAt(secret, f.clock.Now())
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: next}, clientAddr); err != nil {
		t.Fatalf("next code: %v", err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	viewer, _, _ := f.store.UserByUsername(ctx, "viewer")
	_, codes := f.enroll(t, "viewer")

	// Codes are accepted in any case and with spaces instead of dashes.
	typed := strings.ToUpper(strings.ReplaceAll(codes[0], "-", " "))
	challenge := f.passwordStep(t, "viewer", viewerPassword)
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: typed}, clientAddr); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if status, _ := f.svc.TwoFactorStatus(ctx, viewer.ID); status.RecoveryCodesLeft != auth.RecoveryCodeCount-1 {
		t.Errorf("RecoveryCodesLeft = %d after one use", status.RecoveryCodesLeft)
	}

	// Each code works once.
	challenge = f.passwordStep(t, "viewer", viewerPassword)
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: codes[0]}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("used recovery code: %v, want ErrInvalidCode", err)
	}
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: "not-a-code"}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("malformed recovery code: %v, want ErrInvalidCode", err)
	}

	// Regenerating needs the password and replaces every code.
	if _, err := f.svc.RegenerateRecoveryCodes(ctx, viewer.ID, "wrong password 1"); !errors.Is(err, auth.ErrWrongPassword) {
		t.Errorf("RegenerateRecoveryCodes(wrong password): %v, want ErrWrongPassword", err)
	}
	fresh, err := f.svc.RegenerateRecoveryCodes(ctx, viewer.ID, viewerPassword)
	if err != nil || len(fresh) != auth.RecoveryCodeCount {
		t.Fatalf("RegenerateRecoveryCodes = %d codes, %v", len(fresh), err)
	}
	if status, _ := f.svc.TwoFactorStatus(ctx, viewer.ID); status.RecoveryCodesLeft != auth.RecoveryCodeCount {
		t.Errorf("RecoveryCodesLeft = %d after regenerating", status.RecoveryCodesLeft)
	}
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: codes[1]}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Errorf("old recovery code after regenerating: %v, want ErrInvalidCode", err)
	}
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: fresh[0]}, clientAddr); err != nil {
		t.Errorf("new recovery code: %v", err)
	}

	admin, _, _ := f.store.UserByUsername(ctx, "admin")
	if _, err := f.svc.RegenerateRecoveryCodes(ctx, admin.ID, adminPassword); !errors.Is(err, auth.ErrTwoFactorNotEnabled) {
		t.Errorf("RegenerateRecoveryCodes without two-factor: %v, want ErrTwoFactorNotEnabled", err)
	}
}

func TestCodeLockout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	secret, _ := f.enroll(t, "viewer")

	challenge := f.passwordStep(t, "viewer", viewerPassword)
	for i := range auth.DefaultCodeLimit.FreeAttempts {
		if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: "000000"}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
			t.Fatalf("attempt %d: %v, want ErrInvalidCode", i+1, err)
		}
	}
	// One more failure starts a lockout...
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: "000000"}, clientAddr); !errors.Is(err, auth.ErrInvalidCode) {
		t.Fatalf("attempt past the free ones: %v", err)
	}
	// ...that blocks even the right code.
	code := auth.TOTPCodeAt(secret, f.clock.Now())
	_, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr)
	if _, ok := errors.AsType[*auth.RateLimitError](err); !ok {
		t.Fatalf("right code while locked out: %v, want *RateLimitError", err)
	}

	// Signing in with the password again does not clear the code lockout.
	challenge = f.passwordStep(t, "viewer", viewerPassword)
	_, _, err = f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr)
	if _, ok := errors.AsType[*auth.RateLimitError](err); !ok {
		t.Fatalf("right code after a new password step: %v, want *RateLimitError", err)
	}

	// Recovery codes are throttled the same way.
	_, _, err = f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{RecoveryCode: "aaaa-aaaa-aaaa-aaaa"}, clientAddr)
	if _, ok := errors.AsType[*auth.RateLimitError](err); !ok {
		t.Fatalf("recovery code while locked out: %v, want *RateLimitError", err)
	}

	f.clock.Advance(time.Minute)
	code = auth.TOTPCodeAt(secret, f.clock.Now())
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: code}, clientAddr); err != nil {
		t.Fatalf("after the lockout: %v", err)
	}
}

func TestDisableAndReset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	viewer, _, _ := f.store.UserByUsername(ctx, "viewer")
	f.enroll(t, "viewer")

	if err := f.svc.DisableTwoFactor(ctx, viewer.ID, "wrong password 1"); !errors.Is(err, auth.ErrWrongPassword) {
		t.Errorf("DisableTwoFactor(wrong password): %v, want ErrWrongPassword", err)
	}
	if err := f.svc.DisableTwoFactor(ctx, viewer.ID, viewerPassword); err != nil {
		t.Fatalf("DisableTwoFactor: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr); err != nil {
		t.Errorf("Login after disabling: %v", err)
	}
	if status, _ := f.svc.TwoFactorStatus(ctx, viewer.ID); status.Enabled || status.RecoveryCodesLeft != 0 {
		t.Errorf("status after disabling = %+v", status)
	}

	// An admin resets two-factor for a user who lost their phone, even
	// in the middle of their sign-in. The user's sessions end.
	secret, _ := f.enroll(t, "viewer")
	challenge := f.passwordStep(t, "viewer", viewerPassword)
	_, viewerToken, err := f.svc.LoginTwoFactor(ctx, challenge,
		auth.SecondFactor{Code: auth.TOTPCodeAt(secret, f.clock.Now())}, clientAddr)
	if err != nil {
		t.Fatal(err)
	}
	challenge = f.passwordStep(t, "viewer", viewerPassword)
	if err := f.svc.ResetTwoFactor(ctx, f.admin, viewer.ID); err != nil {
		t.Fatalf("ResetTwoFactor: %v", err)
	}
	if _, _, err := f.svc.Authenticate(ctx, viewerToken); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("session after reset: %v, want ErrNoSession", err)
	}
	if _, _, err := f.svc.LoginTwoFactor(ctx, challenge, auth.SecondFactor{Code: "000000"}, clientAddr); !errors.Is(err, auth.ErrChallengeExpired) {
		t.Errorf("challenge after reset: %v, want ErrChallengeExpired", err)
	}
	if _, _, err := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr); err != nil {
		t.Errorf("Login after reset: %v", err)
	}
	if err := f.svc.ResetTwoFactor(ctx, f.admin, 99999); !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("ResetTwoFactor(unknown): %v, want ErrNotFound", err)
	}

	// Admins can't skip the password and the policy by resetting their own
	// two-factor.
	f.enroll(t, "admin")
	if err := f.svc.ResetTwoFactor(ctx, f.admin, f.admin.ID); !errors.Is(err, auth.ErrResetSelf) {
		t.Errorf("ResetTwoFactor(self): %v, want ErrResetSelf", err)
	}
}

func TestRequireTwoFactor(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	viewer, _, _ := f.store.UserByUsername(ctx, "viewer")
	_, viewerToken, err := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr)
	if err != nil {
		t.Fatal(err)
	}

	// An admin without two-factor cannot require it, so they cannot lock
	// themselves out.
	if err := f.svc.SetTwoFactorRequired(ctx, f.admin, true); !errors.Is(err, auth.ErrEnrollFirst) {
		t.Fatalf("SetTwoFactorRequired before enrolling: %v, want ErrEnrollFirst", err)
	}
	f.enroll(t, "admin")
	if err := f.svc.SetTwoFactorRequired(ctx, f.admin, true); err != nil {
		t.Fatalf("SetTwoFactorRequired: %v", err)
	}
	if required, err := f.store.RequireTwoFactor(ctx); err != nil || !required {
		t.Errorf("stored policy = %v, %v", required, err)
	}

	admin, _, _ := f.store.UserByID(ctx, f.admin.ID)
	if must, err := f.svc.EnrollmentRequired(ctx, admin); err != nil || must {
		t.Errorf("EnrollmentRequired(enrolled admin) = %v, %v", must, err)
	}
	if must, err := f.svc.EnrollmentRequired(ctx, viewer); err != nil || !must {
		t.Errorf("EnrollmentRequired(viewer) = %v, %v", must, err)
	}

	// The viewer's existing session is limited to enrollment.
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	serve := func(h http.Handler, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := serve(f.svc.RequireUser(next), viewerToken)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), auth.EnrollmentRequiredCode) {
		t.Errorf("RequireUser for an unenrolled viewer: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(f.svc.RequireSession(next), viewerToken); rec.Code != http.StatusTeapot {
		t.Errorf("RequireSession for an unenrolled viewer: %d", rec.Code)
	}

	// A user who signs in without two-factor still gets a session, which is
	// limited the same way until they enroll.
	if _, _, err := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr); err != nil {
		t.Fatalf("Login: %v", err)
	}
	secret, _ := f.enroll(t, "viewer")
	challenge := f.passwordStep(t, "viewer", viewerPassword)
	_, viewerToken, err = f.svc.LoginTwoFactor(ctx, challenge,
		auth.SecondFactor{Code: auth.TOTPCodeAt(secret, f.clock.Now())}, clientAddr)
	if err != nil {
		t.Fatalf("LoginTwoFactor: %v", err)
	}
	if rec := serve(f.svc.RequireUser(next), viewerToken); rec.Code != http.StatusTeapot {
		t.Errorf("RequireUser after enrolling: %d", rec.Code)
	}

	// While required, users cannot turn two-factor off themselves.
	if err := f.svc.DisableTwoFactor(ctx, viewer.ID, viewerPassword); !errors.Is(err, auth.ErrTwoFactorRequired) {
		t.Errorf("DisableTwoFactor while required: %v, want ErrTwoFactorRequired", err)
	}
	if status, _ := f.svc.TwoFactorStatus(ctx, viewer.ID); !status.Required {
		t.Error("status does not report the requirement")
	}

	// Turning the requirement off needs no two-factor.
	if err := f.svc.SetTwoFactorRequired(ctx, f.admin, false); err != nil {
		t.Fatalf("SetTwoFactorRequired(false): %v", err)
	}
	if err := f.svc.DisableTwoFactor(ctx, viewer.ID, viewerPassword); err != nil {
		t.Errorf("DisableTwoFactor after the requirement was lifted: %v", err)
	}
}

func TestTwoFactorPolicyIsLoadedFromStore(t *testing.T) {
	store := authtest.NewStore()
	if err := store.SetRequireTwoFactor(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	svc := newService(t, store, &fakeClock{t: time.Now()})
	if required, err := svc.TwoFactorRequired(context.Background()); err != nil || !required {
		t.Errorf("TwoFactorRequired = %v, %v; want true", required, err)
	}
}

func TestTwoFactorWithoutEncryptionKey(t *testing.T) {
	store := authtest.NewStore()
	svc, err := auth.NewService(store, auth.Options{Params: authtest.FastParams})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, _, err := svc.CreateFirstAdmin(ctx, auth.NewUser{Username: "admin", Password: adminPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BeginEnrollment(ctx, admin.ID); !errors.Is(err, auth.ErrTwoFactorUnavailable) {
		t.Errorf("BeginEnrollment without a key: %v, want ErrTwoFactorUnavailable", err)
	}
}
