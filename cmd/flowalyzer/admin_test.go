package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

func TestParseAdminArgs(t *testing.T) {
	tests := []struct {
		args     []string
		want     adminCommand
		help     bool
		usageErr string
	}{
		{args: []string{"reset-two-factor", "admin"}, want: adminCommand{cmdResetTwoFactor, "admin"}},
		{args: []string{"reset-password", " Admin@Example.com "}, want: adminCommand{cmdResetPassword, "admin@example.com"}},
		{args: []string{"reset-password", "--", "admin"}, want: adminCommand{cmdResetPassword, "admin"}},
		{args: []string{"reset-password", "help"}, want: adminCommand{cmdResetPassword, "help"}},
		{args: []string{"reset-two-factor", "--", "help"}, want: adminCommand{cmdResetTwoFactor, "help"}},
		{args: []string{"reset-two-factor", "--", "-h"}, usageErr: "username may contain only"},
		{args: []string{"--help"}, help: true},
		{args: []string{"-h"}, help: true},
		{args: []string{"help"}, help: true},
		{args: []string{"reset-password", "--help"}, help: true},
		{args: []string{"reset-two-factor", "admin", "-h"}, help: true},
		{args: nil, usageErr: "missing command"},
		{args: []string{"delete-user", "admin"}, usageErr: `unknown command "delete-user"`},
		{args: []string{"reset-password"}, usageErr: "missing username"},
		{args: []string{"reset-password", "a", "b"}, usageErr: "exactly one username"},
		{args: []string{"reset-password", "-force", "admin"}, usageErr: `unknown option "-force"`},
		{args: []string{"reset-password", "bad name"}, usageErr: "username may contain only"},
		{args: []string{"reset-password", ""}, usageErr: "username is required"},
	}
	for _, tt := range tests {
		got, err := parseAdminArgs(tt.args)
		switch {
		case tt.help:
			if !errors.Is(err, errAdminHelp) {
				t.Errorf("parseAdminArgs(%q) error = %v, want help", tt.args, err)
			}
		case tt.usageErr != "":
			var ue *usageError
			if !errors.As(err, &ue) || !strings.Contains(err.Error(), tt.usageErr) {
				t.Errorf("parseAdminArgs(%q) error = %v, want a usage error containing %q", tt.args, err, tt.usageErr)
			}
		default:
			if err != nil || got != tt.want {
				t.Errorf("parseAdminArgs(%q) = %+v, %v, want %+v", tt.args, got, err, tt.want)
			}
		}
	}
}

func TestRunAdminUsage(t *testing.T) {
	noEnv := func(string) string { return "" }

	var stdout, stderr bytes.Buffer
	if code := runAdmin(context.Background(), []string{"--help"}, noEnv, &stdout, &stderr); code != exitOK {
		t.Errorf("--help exit code = %d, want %d", code, exitOK)
	}
	for _, want := range []string{cmdResetTwoFactor, cmdResetPassword} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("help does not list %s:\n%s", want, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("--help wrote to stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := runAdmin(context.Background(), []string{"nope"}, noEnv, &stdout, &stderr); code != exitUsage {
		t.Errorf("unknown command exit code = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr.String(), `unknown command "nope"`) || !strings.Contains(stderr.String(), "Usage:") {
		t.Errorf("unknown command stderr = %q", stderr.String())
	}

	// Configuration errors are errors, not usage mistakes. Only the
	// PostgreSQL settings are needed.
	stderr.Reset()
	if code := runAdmin(context.Background(), []string{cmdResetPassword, "admin"}, noEnv, &stdout, &stderr); code != exitError {
		t.Errorf("missing configuration exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), config.EnvPostgresURL) {
		t.Errorf("missing configuration stderr = %q", stderr.String())
	}
}

func TestRunAdminUnreachableDatabase(t *testing.T) {
	// Port 1 on the loopback interface refuses connections.
	env := adminEnv("postgres://flowalyzer:pw@127.0.0.1:1/flowalyzer?sslmode=disable&connect_timeout=5")
	var stdout, stderr bytes.Buffer
	if code := runAdmin(context.Background(), []string{cmdResetTwoFactor, "admin"}, env, &stdout, &stderr); code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "connect to PostgreSQL") {
		t.Errorf("stderr = %q, want a connection error", stderr.String())
	}
}

func TestNewRandomPassword(t *testing.T) {
	a, b := newRandomPassword(), newRandomPassword()
	if a == b {
		t.Error("two passwords are equal")
	}
	if err := auth.ValidatePassword(a); err != nil {
		t.Errorf("password %q is not valid: %v", a, err)
	}
	if !regexp.MustCompile(`^[A-Z2-7]{26}$`).MatchString(a) {
		t.Errorf("password %q is not 26 upper-case letters and digits", a)
	}
}

// adminEnv returns a getenv for the admin commands that sets only the
// PostgreSQL URL.
func adminEnv(postgresURL string) func(string) string {
	return func(name string) string {
		if name == config.EnvPostgresURL {
			return postgresURL
		}
		return ""
	}
}

// The tests below need a running PostgreSQL server; they skip when
// FLOWALYZER_TEST_POSTGRES_URL is not set. Each uses its own usernames and
// deletes what it creates, so the database may hold other data.

func testPostgres(t *testing.T) (string, *pgxpool.Pool) {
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
	return url, pool
}

// adminTestUser creates an admin with two-factor on, two recovery codes, and
// a session, and deletes it and its audit entries when the test ends.
func adminTestUser(t *testing.T, pool *pgxpool.Pool) auth.User {
	t.Helper()
	ctx := context.Background()
	store := auth.NewPostgresStore(pool)
	name := "cli-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	hash, err := auth.HashPassword("old password 123", auth.Params{Memory: 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	user, err := store.CreateUser(ctx, auth.NewUserRecord{
		Username: name, Role: auth.RoleAdmin, PasswordHash: hash, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, "DELETE FROM audit_log WHERE target_type = 'user' AND target_id = $1", strconv.FormatInt(user.ID, 10))
		_ = store.DeleteUser(ctx, user.ID)
	})
	if err := store.EnableTOTP(ctx, user.ID, []byte("sealed key"), 1, [][]byte{[]byte("code 1"), []byte("code 2")}); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	err = store.CreateSession(ctx, auth.Session{
		TokenHash: []byte(name), UserID: user.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	user.TwoFactorEnabled = true
	return user
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// checkResetEffects checks that the user has no sessions left and that one
// audit entry with action was written by the command line.
func checkResetEffects(t *testing.T, pool *pgxpool.Pool, user auth.User, action string) {
	t.Helper()
	if n := countRows(t, pool, "SELECT count(*) FROM sessions WHERE user_id = $1", user.ID); n != 0 {
		t.Errorf("%d sessions left, want 0", n)
	}
	var actorID *int64
	var actorName, summary string
	err := pool.QueryRow(context.Background(),
		`SELECT actor_id, actor_name, summary FROM audit_log
		 WHERE action = $1 AND target_type = 'user' AND target_id = $2`,
		action, strconv.FormatInt(user.ID, 10)).Scan(&actorID, &actorName, &summary)
	if err != nil {
		t.Fatalf("read the audit entry: %v", err)
	}
	if actorID != nil || actorName != commandLineActor || !strings.Contains(summary, user.Username) ||
		!strings.Contains(summary, "command line") {
		t.Errorf("audit entry: actor %v %q, summary %q", actorID, actorName, summary)
	}
}

func TestAdminResetTwoFactor(t *testing.T) {
	url, pool := testPostgres(t)
	user := adminTestUser(t, pool)

	var stdout, stderr bytes.Buffer
	code := runAdmin(context.Background(), []string{cmdResetTwoFactor, strings.ToUpper(user.Username)}, adminEnv(url), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d; stderr: %s", code, exitOK, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Turned off two-factor") {
		t.Errorf("stdout = %q", stdout.String())
	}

	tf, err := auth.NewPostgresStore(pool).TwoFactor(context.Background(), user.ID)
	if err != nil {
		t.Fatalf("TwoFactor: %v", err)
	}
	if tf.Secret != nil || tf.RecoveryCodesLeft != 0 {
		t.Errorf("two-factor state after reset: secret %v, %d recovery codes", tf.Secret != nil, tf.RecoveryCodesLeft)
	}
	if n := countRows(t, pool, "SELECT count(*) FROM recovery_codes WHERE user_id = $1", user.ID); n != 0 {
		t.Errorf("%d recovery codes left, want 0", n)
	}
	checkResetEffects(t, pool, user, "user.two_factor_reset")

	// Running it again is harmless and says so.
	stdout.Reset()
	if code := runAdmin(context.Background(), []string{cmdResetTwoFactor, user.Username}, adminEnv(url), &stdout, &stderr); code != exitOK {
		t.Fatalf("second run exit code = %d; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "already off") {
		t.Errorf("second run stdout = %q", stdout.String())
	}
	if n := countRows(t, pool,
		"SELECT count(*) FROM audit_log WHERE action = 'user.two_factor_reset' AND target_id = $1 AND summary LIKE '%already off%'",
		strconv.FormatInt(user.ID, 10)); n != 1 {
		t.Errorf("%d audit entries say two-factor was already off, want 1", n)
	}
}

func TestAdminResetPassword(t *testing.T) {
	url, pool := testPostgres(t)
	user := adminTestUser(t, pool)

	var stdout, stderr bytes.Buffer
	code := runAdmin(context.Background(), []string{cmdResetPassword, user.Username}, adminEnv(url), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d; stderr: %s", code, exitOK, stderr.String())
	}
	password := regexp.MustCompile(`(?m)^    ([A-Z2-7]{26})$`).FindStringSubmatch(stdout.String())
	if password == nil {
		t.Fatalf("no password in stdout: %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Two-factor authentication is still on") {
		t.Errorf("stdout does not mention two-factor: %q", stdout.String())
	}

	_, hash, err := auth.NewPostgresStore(pool).UserByUsername(context.Background(), user.Username)
	if err != nil {
		t.Fatalf("UserByUsername: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Errorf("hash %q is not argon2id", hash)
	}
	if ok, _, err := auth.VerifyPassword(hash, password[1]); err != nil || !ok {
		t.Errorf("printed password does not match the stored hash: %v, %v", ok, err)
	}
	if ok, _, _ := auth.VerifyPassword(hash, "old password 123"); ok {
		t.Error("the old password still works")
	}
	checkResetEffects(t, pool, user, "user.password_reset")
}

func TestAdminUnknownUser(t *testing.T) {
	url, _ := testPostgres(t)
	for _, cmd := range []string{cmdResetTwoFactor, cmdResetPassword} {
		var stdout, stderr bytes.Buffer
		code := runAdmin(context.Background(), []string{cmd, "no-such-user-" + strconv.FormatInt(time.Now().UnixNano(), 36)}, adminEnv(url), &stdout, &stderr)
		if code != exitError {
			t.Errorf("%s: exit code = %d, want %d", cmd, code, exitError)
		}
		if !strings.Contains(stderr.String(), "no user is named") || stdout.Len() != 0 {
			t.Errorf("%s: stdout %q, stderr %q", cmd, stdout.String(), stderr.String())
		}
	}
}

// TestAdminUnmigratedDatabase points the command at an empty schema, which
// it must not migrate.
func TestAdminUnmigratedDatabase(t *testing.T) {
	url, pool := testPostgres(t)
	ctx := context.Background()
	schema := "admin_test_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })

	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	var stdout, stderr bytes.Buffer
	code := runAdmin(ctx, []string{cmdResetTwoFactor, "admin"}, adminEnv(url+sep+"search_path="+schema), &stdout, &stderr)
	if code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "no Flowalyzer tables") {
		t.Errorf("stderr = %q", stderr.String())
	}
	if n := countRows(t, pool, "SELECT count(*) FROM pg_tables WHERE schemaname = $1", schema); n != 0 {
		t.Errorf("the command created %d tables", n)
	}
}
