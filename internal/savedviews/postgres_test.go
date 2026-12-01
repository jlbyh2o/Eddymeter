package savedviews_test

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// testPool returns a pool on a migrated test database. It needs a running
// PostgreSQL server: start the development databases with `mise run db:up`;
// the mise environment sets the URL. The database may hold other tests'
// data, so tests create their own users and clean up after themselves.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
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
	return pool
}

// createUser adds a user with a unique name and deletes it, with its
// views, when the test ends.
func createUser(t *testing.T, pool *pgxpool.Pool, role string) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	err := pool.QueryRow(ctx,
		`INSERT INTO users (username, password_hash, role, created_at, updated_at)
		 VALUES ($1, 'x', $2, now(), now()) RETURNING id`,
		"views-test-"+strings.ToLower(rand.Text()[:12]), role).Scan(&id)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM saved_views WHERE owner_id = $1", id)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
	})
	return id
}

func TestPostgresStore(t *testing.T) {
	pool := testPool(t)
	users := [3]int64{createUser(t, pool, "viewer"), createUser(t, pool, "viewer"), createUser(t, pool, "admin")}
	var created []int64
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM saved_views WHERE id = ANY($1)", created)
	})
	store := &trackingStore{PostgresStore: savedviews.NewPostgresStore(pool), created: &created}
	exerciseService(t, store, users, func(id int64) {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", id); err != nil {
			t.Fatalf("delete user: %v", err)
		}
	})
}

func TestPostgresConstraints(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	owner := createUser(t, pool, "viewer")
	now := time.Now()
	// A view must be owned or shared, and its state an object with a
	// version, even if written without the application's checks.
	insert := `INSERT INTO saved_views (name, name_key, owner_id, shared, state, created_at, updated_at)
		VALUES ('a', 'a', $1, false, $2::jsonb, $3, $3)`
	for _, tc := range []struct {
		owner *int64
		state string
	}{
		{nil, `{"version":1,"search":{}}`},
		{&owner, `[1]`},
		{&owner, `{"search":{}}`},
	} {
		if _, err := pool.Exec(ctx, insert, tc.owner, tc.state, now); err == nil {
			t.Errorf("accepted owner %v, state %s", tc.owner, tc.state)
		}
	}
}

// trackingStore records the IDs of created views so the test can delete
// them.
type trackingStore struct {
	*savedviews.PostgresStore
	created *[]int64
}

func (s *trackingStore) CreateView(ctx context.Context, nv savedviews.NewView, limit int, now time.Time) (savedviews.View, error) {
	v, err := s.PostgresStore.CreateView(ctx, nv, limit, now)
	if err == nil {
		*s.created = append(*s.created, v.ID)
	}
	return v, err
}
