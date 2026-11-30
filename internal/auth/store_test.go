package auth_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/auth/authtest"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// The same behavior is checked against the in-memory store and, when
// FLOWALYZER_TEST_POSTGRES_URL is set, against PostgreSQL.

func TestMemoryStore(t *testing.T) {
	testStore(t, func(*testing.T) auth.Store { return authtest.NewStore() })
}

func TestPostgresStore(t *testing.T) {
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	testStore(t, func(t *testing.T) auth.Store {
		truncate(t, pool)
		return auth.NewPostgresStore(pool)
	})
}

func truncate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), "TRUNCATE users, sessions RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func record(username string, role auth.Role) auth.NewUserRecord {
	return auth.NewUserRecord{
		Username:     username,
		DisplayName:  "User " + username,
		Role:         role,
		PasswordHash: "hash-" + username,
		CreatedAt:    time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
	}
}

func testStore(t *testing.T, newStore func(*testing.T) auth.Store) {
	ctx := context.Background()

	t.Run("users", func(t *testing.T) {
		s := newStore(t)
		if n, err := s.CountUsers(ctx); err != nil || n != 0 {
			t.Fatalf("CountUsers = %d, %v; want 0", n, err)
		}
		admin, err := s.CreateFirstUser(ctx, record("admin", auth.RoleAdmin))
		if err != nil {
			t.Fatalf("CreateFirstUser: %v", err)
		}
		if admin.ID == 0 || admin.Username != "admin" || admin.DisplayName != "User admin" || admin.Role != auth.RoleAdmin {
			t.Errorf("created %+v", admin)
		}
		if _, err := s.CreateFirstUser(ctx, record("again", auth.RoleAdmin)); !errors.Is(err, auth.ErrSetupComplete) {
			t.Errorf("second CreateFirstUser: %v, want ErrSetupComplete", err)
		}
		viewer, err := s.CreateUser(ctx, record("viewer", auth.RoleViewer))
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if _, err := s.CreateUser(ctx, record("viewer", auth.RoleViewer)); !errors.Is(err, auth.ErrUsernameTaken) {
			t.Errorf("duplicate CreateUser: %v, want ErrUsernameTaken", err)
		}

		got, hash, err := s.UserByUsername(ctx, "viewer")
		if err != nil || got.ID != viewer.ID || hash != "hash-viewer" {
			t.Errorf("UserByUsername = %+v, %q, %v", got, hash, err)
		}
		if _, _, err := s.UserByUsername(ctx, "nobody"); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("UserByUsername(nobody): %v, want ErrNotFound", err)
		}
		got, _, err = s.UserByID(ctx, admin.ID)
		if err != nil || got.Username != "admin" {
			t.Errorf("UserByID = %+v, %v", got, err)
		}
		if _, _, err := s.UserByID(ctx, 99999); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("UserByID(unknown): %v, want ErrNotFound", err)
		}

		users, err := s.ListUsers(ctx)
		if err != nil || len(users) != 2 || users[0].Username != "admin" || users[1].Username != "viewer" {
			t.Errorf("ListUsers = %+v, %v", users, err)
		}

		name := "Renamed"
		updated, err := s.UpdateUser(ctx, viewer.ID, auth.UserUpdate{DisplayName: &name})
		if err != nil || updated.DisplayName != "Renamed" || updated.Role != auth.RoleViewer {
			t.Errorf("UpdateUser(name) = %+v, %v", updated, err)
		}
		if _, err := s.UpdateUser(ctx, 99999, auth.UserUpdate{DisplayName: &name}); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("UpdateUser(unknown): %v, want ErrNotFound", err)
		}

		if err := s.SetPasswordHash(ctx, viewer.ID, "new-hash"); err != nil {
			t.Fatal(err)
		}
		if _, hash, _ := s.UserByID(ctx, viewer.ID); hash != "new-hash" {
			t.Errorf("hash = %q after SetPasswordHash", hash)
		}
		if err := s.SetPasswordHash(ctx, 99999, "x"); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("SetPasswordHash(unknown): %v, want ErrNotFound", err)
		}

		at := time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)
		if err := s.RecordLogin(ctx, viewer.ID, at); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := s.UserByID(ctx, viewer.ID); got.LastLoginAt == nil || !got.LastLoginAt.Equal(at) {
			t.Errorf("LastLoginAt = %v, want %v", got.LastLoginAt, at)
		}
	})

	t.Run("last admin", func(t *testing.T) {
		s := newStore(t)
		admin, _ := s.CreateFirstUser(ctx, record("admin", auth.RoleAdmin))
		viewer, _ := s.CreateUser(ctx, record("viewer", auth.RoleViewer))
		viewerRole, adminRole := auth.RoleViewer, auth.RoleAdmin

		if _, err := s.UpdateUser(ctx, admin.ID, auth.UserUpdate{Role: &viewerRole}); !errors.Is(err, auth.ErrLastAdmin) {
			t.Errorf("demote last admin: %v, want ErrLastAdmin", err)
		}
		if err := s.DeleteUser(ctx, admin.ID); !errors.Is(err, auth.ErrLastAdmin) {
			t.Errorf("delete last admin: %v, want ErrLastAdmin", err)
		}
		if err := s.DeleteUser(ctx, 99999); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("delete unknown: %v, want ErrNotFound", err)
		}
		if _, err := s.UpdateUser(ctx, viewer.ID, auth.UserUpdate{Role: &adminRole}); err != nil {
			t.Fatalf("promote: %v", err)
		}

		// Two admins demoting each other at once must not both succeed.
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []int64{admin.ID, viewer.ID} {
			wg.Go(func() {
				_, errs[i] = s.UpdateUser(ctx, id, auth.UserUpdate{Role: &viewerRole})
			})
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Errorf("concurrent demotions returned %v and %v; want exactly one ErrLastAdmin", errs[0], errs[1])
		}
		users, _ := s.ListUsers(ctx)
		admins := 0
		for _, u := range users {
			if u.Role == auth.RoleAdmin {
				admins++
			}
		}
		if admins != 1 {
			t.Errorf("%d admins left, want 1", admins)
		}
	})

	t.Run("concurrent first user", func(t *testing.T) {
		s := newStore(t)
		var wg sync.WaitGroup
		var mu sync.Mutex
		created := 0
		for _, name := range []string{"a", "b", "c", "d", "e"} {
			wg.Go(func() {
				if _, err := s.CreateFirstUser(ctx, record(name, auth.RoleAdmin)); err == nil {
					mu.Lock()
					created++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if n, _ := s.CountUsers(ctx); created != 1 || n != 1 {
			t.Errorf("created %d first users and stored %d, want 1", created, n)
		}
	})

	t.Run("sessions", func(t *testing.T) {
		s := newStore(t)
		admin, _ := s.CreateFirstUser(ctx, record("admin", auth.RoleAdmin))
		viewer, _ := s.CreateUser(ctx, record("viewer", auth.RoleViewer))
		start := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		newSession := func(id byte, userID int64, expires time.Time) []byte {
			hash := make([]byte, 32)
			hash[0] = id
			err := s.CreateSession(ctx, auth.Session{
				TokenHash: hash, UserID: userID, CreatedAt: start, LastSeenAt: start, ExpiresAt: expires,
			})
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			return hash
		}
		a1 := newSession(1, admin.ID, start.Add(time.Hour))
		a2 := newSession(2, admin.ID, start.Add(time.Hour))
		v1 := newSession(3, viewer.ID, start.Add(time.Minute))

		sess, user, err := s.SessionByHash(ctx, a1)
		if err != nil || user.ID != admin.ID || sess.UserID != admin.ID || !sess.ExpiresAt.Equal(start.Add(time.Hour)) {
			t.Fatalf("SessionByHash = %+v, %+v, %v", sess, user, err)
		}
		if _, _, err := s.SessionByHash(ctx, make([]byte, 32)); !errors.Is(err, auth.ErrNotFound) {
			t.Errorf("SessionByHash(unknown): %v, want ErrNotFound", err)
		}

		later := start.Add(30 * time.Minute)
		if err := s.TouchSession(ctx, a1, later); err != nil {
			t.Fatal(err)
		}
		if sess, _, _ := s.SessionByHash(ctx, a1); !sess.LastSeenAt.Equal(later) {
			t.Errorf("LastSeenAt = %v, want %v", sess.LastSeenAt, later)
		}

		// v1 has expired; a2 has been idle since start.
		n, err := s.DeleteExpiredSessions(ctx, start.Add(2*time.Minute), start.Add(10*time.Minute))
		if err != nil || n != 2 {
			t.Errorf("DeleteExpiredSessions = %d, %v; want 2", n, err)
		}
		for _, hash := range [][]byte{a2, v1} {
			if _, _, err := s.SessionByHash(ctx, hash); !errors.Is(err, auth.ErrNotFound) {
				t.Errorf("session %d survived DeleteExpiredSessions", hash[0])
			}
		}

		a3 := newSession(4, admin.ID, start.Add(time.Hour))
		a4 := newSession(5, admin.ID, start.Add(time.Hour))
		if err := s.DeleteUserSessions(ctx, admin.ID, a3); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SessionByHash(ctx, a3); err != nil {
			t.Errorf("kept session was deleted: %v", err)
		}
		for _, hash := range [][]byte{a1, a4} {
			if _, _, err := s.SessionByHash(ctx, hash); !errors.Is(err, auth.ErrNotFound) {
				t.Errorf("session %d survived DeleteUserSessions", hash[0])
			}
		}
		if err := s.DeleteUserSessions(ctx, admin.ID, nil); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SessionByHash(ctx, a3); !errors.Is(err, auth.ErrNotFound) {
			t.Error("DeleteUserSessions(nil) kept a session")
		}

		v2 := newSession(6, viewer.ID, start.Add(time.Hour))
		if err := s.DeleteSession(ctx, v2); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SessionByHash(ctx, v2); !errors.Is(err, auth.ErrNotFound) {
			t.Error("DeleteSession kept the session")
		}

		v3 := newSession(7, viewer.ID, start.Add(time.Hour))
		if err := s.DeleteUser(ctx, viewer.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SessionByHash(ctx, v3); !errors.Is(err, auth.ErrNotFound) {
			t.Error("deleting a user kept their session")
		}
	})
}
