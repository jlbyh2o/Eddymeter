package auth_test

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/auth/authtest"
	"github.com/jlbyh2o/Flowalyzer/internal/secrets"
)

const (
	adminPassword  = "admin password 1"
	viewerPassword = "viewer password 1"
	clientAddr     = "192.0.2.10:50000"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fixture struct {
	svc   *auth.Service
	store *authtest.Store
	clock *fakeClock
	admin auth.User
}

func newBox(t *testing.T) *secrets.Box {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func newService(t *testing.T, store auth.Store, clock *fakeClock) *auth.Service {
	t.Helper()
	svc, err := auth.NewService(store, auth.Options{
		Params:          authtest.FastParams,
		IdleTimeout:     time.Hour,
		AbsoluteTimeout: 24 * time.Hour,
		Now:             clock.Now,
		Secrets:         newBox(t),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

// newFixture returns a service with one admin ("admin") and one viewer
// ("viewer").
func newFixture(t *testing.T) *fixture {
	t.Helper()
	clock := &fakeClock{t: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)}
	store := authtest.NewStore()
	svc := newService(t, store, clock)
	ctx := context.Background()
	admin, _, err := svc.CreateFirstAdmin(ctx, auth.NewUser{Username: "Admin", DisplayName: "The Admin", Password: adminPassword})
	if err != nil {
		t.Fatalf("CreateFirstAdmin: %v", err)
	}
	if _, err := svc.CreateUser(ctx, auth.NewUser{Username: "viewer", Password: viewerPassword, Role: auth.RoleViewer}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return &fixture{svc: svc, store: store, clock: clock, admin: admin}
}

func TestSetupFlow(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	svc := newService(t, authtest.NewStore(), clock)
	ctx := context.Background()

	needed, err := svc.SetupNeeded(ctx)
	if err != nil || !needed {
		t.Fatalf("SetupNeeded = %v, %v; want true", needed, err)
	}
	user, token, err := svc.CreateFirstAdmin(ctx, auth.NewUser{Username: " Root ", Password: adminPassword, Role: auth.RoleViewer})
	if err != nil {
		t.Fatalf("CreateFirstAdmin: %v", err)
	}
	if user.Username != "root" || user.Role != auth.RoleAdmin {
		t.Errorf("user = %+v, want username root with the admin role", user)
	}
	if token == "" {
		t.Error("CreateFirstAdmin returned no session token")
	}
	if got, _, err := svc.Authenticate(ctx, token); err != nil || got.ID != user.ID {
		t.Errorf("Authenticate(first admin token) = %+v, %v", got, err)
	}

	needed, _ = svc.SetupNeeded(ctx)
	if needed {
		t.Error("SetupNeeded is still true")
	}
	_, _, err = svc.CreateFirstAdmin(ctx, auth.NewUser{Username: "other", Password: adminPassword})
	if !errors.Is(err, auth.ErrSetupComplete) {
		t.Errorf("second CreateFirstAdmin: %v, want ErrSetupComplete", err)
	}
}

func TestCreateFirstAdminIsRaceSafe(t *testing.T) {
	svc := newService(t, authtest.NewStore(), &fakeClock{t: time.Now()})
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for i := range 10 {
		wg.Go(func() {
			_, _, err := svc.CreateFirstAdmin(context.Background(), auth.NewUser{
				Username: "admin" + string(rune('a'+i)), Password: adminPassword,
			})
			if err == nil {
				mu.Lock()
				created++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if created != 1 {
		t.Errorf("%d first admins created, want 1", created)
	}
}

func TestLogin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	user, token, err := f.svc.Login(ctx, "ADMIN", adminPassword, clientAddr)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if user.ID != f.admin.ID || user.LastLoginAt == nil {
		t.Errorf("Login user = %+v, want the admin with a login time", user)
	}
	got, sess, err := f.svc.Authenticate(ctx, token)
	if err != nil || got.ID != f.admin.ID {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}
	if !sess.ExpiresAt.Equal(f.clock.Now().Add(24 * time.Hour)) {
		t.Errorf("session expires %v, want 24h from now", sess.ExpiresAt)
	}

	for name, tc := range map[string]struct{ user, password string }{
		"wrong password": {"admin", "not the password"},
		"unknown user":   {"nobody", adminPassword},
	} {
		if _, _, err := f.svc.Login(ctx, tc.user, tc.password, clientAddr); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%s: %v, want ErrInvalidCredentials", name, err)
		}
	}
}

func TestLoginRateLimitsByUsername(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := range auth.DefaultUserLimit.FreeAttempts + 1 {
		// Vary the address so only the username limit applies.
		addr := "192.0.2." + string(rune('1'+i)) + ":1"
		if _, _, err := f.svc.Login(ctx, "admin", "wrong password!", addr); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	_, _, err := f.svc.Login(ctx, "admin", adminPassword, "198.51.100.1:1")
	var limited *auth.RateLimitError
	if !errors.As(err, &limited) || limited.Seconds() < 1 {
		t.Fatalf("Login while locked out: %v, want a RateLimitError", err)
	}

	// Unknown usernames are throttled the same way, so lockouts do not
	// reveal which accounts exist.
	for range auth.DefaultUserLimit.FreeAttempts + 1 {
		_, _, _ = f.svc.Login(ctx, "ghost", "wrong password!", "203.0.113.1:1")
	}
	if _, _, err := f.svc.Login(ctx, "ghost", "x", "203.0.113.2:1"); !errors.As(err, &limited) {
		t.Errorf("unknown user: %v, want a RateLimitError", err)
	}

	f.clock.Advance(auth.DefaultUserLimit.MaxDelay)
	if _, _, err := f.svc.Login(ctx, "admin", adminPassword, "198.51.100.1:1"); err != nil {
		t.Errorf("Login after the lockout: %v", err)
	}
}

func TestLoginRateLimitsByClient(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := range auth.DefaultIPLimit.FreeAttempts + 1 {
		_, _, _ = f.svc.Login(ctx, "user"+string(rune('a'+i)), "wrong password!", clientAddr)
	}
	var limited *auth.RateLimitError
	if _, _, err := f.svc.Login(ctx, "admin", adminPassword, clientAddr); !errors.As(err, &limited) {
		t.Errorf("Login from a locked-out address: %v, want a RateLimitError", err)
	}
	if _, _, err := f.svc.Login(ctx, "admin", adminPassword, "198.51.100.1:1"); err != nil {
		t.Errorf("Login from another address: %v", err)
	}
}

func TestSuccessfulLoginsDoNotCountAgainstClient(t *testing.T) {
	f := newFixture(t)
	for i := range auth.DefaultIPLimit.FreeAttempts * 2 {
		if _, _, err := f.svc.Login(context.Background(), "admin", adminPassword, clientAddr); err != nil {
			t.Fatalf("login %d: %v", i+1, err)
		}
	}
}

func TestLoginUpgradesOldHashes(t *testing.T) {
	clock := &fakeClock{t: time.Now()}
	store := authtest.NewStore()
	weak := newService(t, store, clock)
	user, _, err := weak.CreateFirstAdmin(context.Background(), auth.NewUser{Username: "admin", Password: adminPassword})
	if err != nil {
		t.Fatal(err)
	}

	stronger := authtest.FastParams
	stronger.Iterations++
	svc, err := auth.NewService(store, auth.Options{Params: stronger, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Login(context.Background(), "admin", adminPassword, clientAddr); err != nil {
		t.Fatalf("Login: %v", err)
	}
	_, hash, _ := store.UserByID(context.Background(), user.ID)
	if _, p, err := auth.VerifyPassword(hash, adminPassword); err != nil || p != stronger {
		t.Errorf("stored hash parameters %+v, %v; want %+v", p, err, stronger)
	}
}

func TestSessionExpiry(t *testing.T) {
	ctx := context.Background()

	t.Run("idle", func(t *testing.T) {
		f := newFixture(t)
		before := f.store.SessionCount()
		_, token, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
		f.clock.Advance(59 * time.Minute)
		if _, _, err := f.svc.Authenticate(ctx, token); err != nil {
			t.Fatalf("Authenticate before the idle timeout: %v", err)
		}
		// Using the session restarted the idle timer.
		f.clock.Advance(59 * time.Minute)
		if _, _, err := f.svc.Authenticate(ctx, token); err != nil {
			t.Fatalf("Authenticate after activity: %v", err)
		}
		f.clock.Advance(time.Hour)
		if _, _, err := f.svc.Authenticate(ctx, token); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("Authenticate after the idle timeout: %v, want ErrNoSession", err)
		}
		if n := f.store.SessionCount(); n != before {
			t.Errorf("%d sessions stored, want %d after deleting the expired one", n, before)
		}
	})

	t.Run("absolute", func(t *testing.T) {
		f := newFixture(t)
		_, token, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
		for range 30 {
			f.clock.Advance(50 * time.Minute)
			_, _, _ = f.svc.Authenticate(ctx, token)
		}
		if _, _, err := f.svc.Authenticate(ctx, token); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("Authenticate after the absolute timeout: %v, want ErrNoSession", err)
		}
	})
}

func TestAuthenticateRejectsBadTokens(t *testing.T) {
	f := newFixture(t)
	for _, token := range []string{"", "nope", string(make([]byte, 500))} {
		if _, _, err := f.svc.Authenticate(context.Background(), token); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("Authenticate(%q): %v, want ErrNoSession", token, err)
		}
	}
}

func TestLogout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, token, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	if err := f.svc.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Authenticate(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Authenticate after Logout: %v, want ErrNoSession", err)
	}
}

func TestChangePassword(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, current, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	_, other, _ := f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	_, sess, _ := f.svc.Authenticate(ctx, current)

	err := f.svc.ChangePassword(ctx, f.admin.ID, "wrong password!", "brand new password", sess.TokenHash)
	if !errors.Is(err, auth.ErrWrongPassword) {
		t.Fatalf("wrong current password: %v, want ErrWrongPassword", err)
	}
	var invalid *auth.ValidationError
	if err := f.svc.ChangePassword(ctx, f.admin.ID, adminPassword, "short", sess.TokenHash); !errors.As(err, &invalid) {
		t.Fatalf("short new password: %v, want a ValidationError", err)
	}
	if err := f.svc.ChangePassword(ctx, f.admin.ID, adminPassword, "brand new password", sess.TokenHash); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	if _, _, err := f.svc.Authenticate(ctx, current); err != nil {
		t.Errorf("the session that changed the password ended: %v", err)
	}
	if _, _, err := f.svc.Authenticate(ctx, other); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("another session survived the password change: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, "admin", "brand new password", clientAddr); err != nil {
		t.Errorf("Login with the new password: %v", err)
	}
}

func TestResetPasswordEndsSessions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	viewer, token, _ := f.svc.Login(ctx, "viewer", viewerPassword, clientAddr)
	if err := f.svc.ResetPassword(ctx, viewer.ID, "reset by the admin", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Authenticate(ctx, token); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("viewer session survived a password reset: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, "viewer", "reset by the admin", clientAddr); err != nil {
		t.Errorf("Login with the reset password: %v", err)
	}
	if err := f.svc.ResetPassword(ctx, 999, "reset by the admin", nil); !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("reset unknown user: %v, want ErrNotFound", err)
	}
}

func TestUserManagementGuards(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	viewer := auth.RoleViewer
	admin := auth.RoleAdmin

	if _, err := f.svc.UpdateUser(ctx, f.admin.ID, auth.UserUpdate{Role: &viewer}); !errors.Is(err, auth.ErrLastAdmin) {
		t.Errorf("demote the last admin: %v, want ErrLastAdmin", err)
	}

	second, err := f.svc.CreateUser(ctx, auth.NewUser{Username: "second", Password: adminPassword, Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteUser(ctx, second.ID, second.ID); !errors.Is(err, auth.ErrDeleteSelf) {
		t.Errorf("delete self: %v, want ErrDeleteSelf", err)
	}
	if _, err := f.svc.UpdateUser(ctx, f.admin.ID, auth.UserUpdate{Role: &viewer}); err != nil {
		t.Errorf("demote an admin when another exists: %v", err)
	}
	if err := f.svc.DeleteUser(ctx, f.admin.ID, second.ID); !errors.Is(err, auth.ErrLastAdmin) {
		t.Errorf("delete the last admin: %v, want ErrLastAdmin", err)
	}
	if _, err := f.svc.UpdateUser(ctx, f.admin.ID, auth.UserUpdate{Role: &admin}); err != nil {
		t.Errorf("promote: %v", err)
	}
	if err := f.svc.DeleteUser(ctx, f.admin.ID, second.ID); err != nil {
		t.Errorf("delete an admin when another exists: %v", err)
	}
}

func TestCreateUserValidation(t *testing.T) {
	f := newFixture(t)
	tests := map[string]auth.NewUser{
		"empty username":    {Username: " ", Password: adminPassword, Role: auth.RoleViewer},
		"bad characters":    {Username: "a b", Password: adminPassword, Role: auth.RoleViewer},
		"leading dot":       {Username: ".alice", Password: adminPassword, Role: auth.RoleViewer},
		"short password":    {Username: "alice", Password: "short", Role: auth.RoleViewer},
		"unknown role":      {Username: "alice", Password: adminPassword, Role: "root"},
		"long display name": {Username: "alice", Password: adminPassword, Role: auth.RoleViewer, DisplayName: string(make([]rune, 101))},
	}
	for name, in := range tests {
		var invalid *auth.ValidationError
		if _, err := f.svc.CreateUser(context.Background(), in); !errors.As(err, &invalid) {
			t.Errorf("%s: %v, want a ValidationError", name, err)
		}
	}
	_, err := f.svc.CreateUser(context.Background(), auth.NewUser{Username: "VIEWER", Password: adminPassword, Role: auth.RoleViewer})
	if !errors.Is(err, auth.ErrUsernameTaken) {
		t.Errorf("duplicate username in another case: %v, want ErrUsernameTaken", err)
	}
}

func TestRunDeletesExpiredSessions(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, _, _ = f.svc.Login(ctx, "admin", adminPassword, clientAddr)
	f.clock.Advance(2 * time.Hour)
	done := make(chan struct{})
	go func() { f.svc.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.store.SessionCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if n := f.store.SessionCount(); n != 0 {
		t.Errorf("%d sessions left, want 0", n)
	}
}
