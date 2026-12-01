package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// adminUsage is printed by "flowalyzer admin --help" and after a usage
// error.
const adminUsage = `Usage: flowalyzer admin <command> <username>

Recover an account when nobody can sign in, for example after the only
admin loses their two-factor device and recovery codes, or forgets their
password.

Commands:
  reset-two-factor <username>  Turn off two-factor sign-in for the user and
                               delete their recovery codes.
  reset-password <username>    Give the user a new random password and print
                               it once.

Both commands sign the user out everywhere and record the change in the
audit log. They use the same database settings as the service
(FLOWALYZER_POSTGRES_URL and FLOWALYZER_POSTGRES_PASSWORD_FILE), so with
Docker Compose, run them in the running container:

  docker compose exec flowalyzer /flowalyzer admin reset-two-factor <username>
`

// Admin commands.
const (
	cmdResetTwoFactor = "reset-two-factor"
	cmdResetPassword  = "reset-password"
)

// commandLineActor names the actor in audit entries written by the admin
// commands, which have no signed-in account.
const commandLineActor = "command line"

// adminConnectTimeout bounds connecting to PostgreSQL. Unlike the service,
// the admin commands do not wait for the database to start.
const adminConnectTimeout = 15 * time.Second

// adminAuditTimeout bounds writing the audit entry for a change.
const adminAuditTimeout = 10 * time.Second

// Exit codes of the admin commands.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// errAdminHelp is returned by parseAdminArgs when help was asked for.
var errAdminHelp = errors.New("help requested")

// usageError is a mistake in the command line.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// adminCommand is a parsed admin command line.
type adminCommand struct {
	name     string
	username string
}

// parseAdminArgs parses the arguments after "admin".
func parseAdminArgs(args []string) (adminCommand, error) {
	if len(args) == 0 {
		return adminCommand{}, &usageError{"missing command"}
	}
	name, rest := args[0], args[1:]
	if name == "help" || isHelpFlag(name) {
		return adminCommand{}, errAdminHelp
	}
	if name != cmdResetTwoFactor && name != cmdResetPassword {
		return adminCommand{}, &usageError{fmt.Sprintf("unknown command %q", name)}
	}
	// After the command, only flags ask for help: "help" is a valid
	// username. Everything after "--" is an operand.
	var operands []string
parse:
	for i, arg := range rest {
		switch {
		case arg == "--":
			operands = append(operands, rest[i+1:]...)
			break parse
		case isHelpFlag(arg):
			return adminCommand{}, errAdminHelp
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			return adminCommand{}, &usageError{fmt.Sprintf("%s: unknown option %q", name, arg)}
		default:
			operands = append(operands, arg)
		}
	}
	switch len(operands) {
	case 0:
		return adminCommand{}, &usageError{name + ": missing username"}
	case 1:
	default:
		return adminCommand{}, &usageError{name + ": give exactly one username"}
	}
	username := auth.NormalizeUsername(operands[0])
	if err := auth.ValidateUsername(username); err != nil {
		return adminCommand{}, &usageError{fmt.Sprintf("%s: %v", name, err)}
	}
	return adminCommand{name: name, username: username}, nil
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help"
}

// runAdmin runs "flowalyzer admin" and returns the process exit code: 0 on
// success, 1 on error, and 2 for a bad command line.
func runAdmin(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cmd, err := parseAdminArgs(args)
	if errors.Is(err, errAdminHelp) {
		_, _ = fmt.Fprint(stdout, adminUsage)
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "flowalyzer admin: %v\n\n%s", err, adminUsage)
		return exitUsage
	}

	if err := adminMain(ctx, cmd, getenv, stdout, stderr); err != nil {
		_, _ = fmt.Fprintf(stderr, "flowalyzer admin %s: %v\n", cmd.name, err)
		return exitError
	}
	return exitOK
}

// adminMain connects to PostgreSQL and runs cmd.
func adminMain(ctx context.Context, cmd adminCommand, getenv func(string) string, stdout, stderr io.Writer) error {
	url, err := config.LoadPostgresURL(getenv)
	if err != nil {
		return err
	}
	pool, err := openAdminPostgres(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	tool, err := newAdminTool(pool, stderr)
	if err != nil {
		return err
	}
	switch cmd.name {
	case cmdResetTwoFactor:
		return tool.resetTwoFactor(ctx, cmd.username, stdout)
	case cmdResetPassword:
		return tool.resetPassword(ctx, cmd.username, stdout)
	default:
		return fmt.Errorf("unknown command %q", cmd.name)
	}
}

// openAdminPostgres connects to PostgreSQL and checks that the schema is up
// to date, without applying migrations: that is the service's job.
func openAdminPostgres(ctx context.Context, url string) (*pgxpool.Pool, error) {
	connectCtx, cancel := context.WithTimeout(ctx, adminConnectTimeout)
	defer cancel()
	pool, err := postgres.Open(connectCtx, url)
	if err != nil {
		return nil, fmt.Errorf("%w; check that PostgreSQL is running and that %s is right", err, config.EnvPostgresURL)
	}
	if err := checkSchema(connectCtx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// checkSchema returns an error if the database is missing migrations this
// build includes.
func checkSchema(ctx context.Context, pool *pgxpool.Pool) error {
	pending, err := postgres.Pending(ctx, pool)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	if pending[0] == 1 {
		return errors.New("the database has no Flowalyzer tables yet; start Flowalyzer once so it can create them, then try again")
	}
	return fmt.Errorf("the database schema is out of date (%d update(s) not applied); start this version of Flowalyzer once so it can update the schema, then try again", len(pending))
}

// adminTool performs the admin commands.
type adminTool struct {
	users *auth.PostgresStore
	authn *auth.Service
	audit *audit.Service
	// warn receives problems that don't stop a command, such as an audit
	// entry that could not be written.
	warn io.Writer
}

func newAdminTool(pool *pgxpool.Pool, warn io.Writer) (*adminTool, error) {
	users := auth.NewPostgresStore(pool)
	// Resetting needs neither the TOTP encryption key nor the service's
	// log output.
	authn, err := auth.NewService(users, auth.Options{})
	if err != nil {
		return nil, err
	}
	return &adminTool{
		users: users,
		authn: authn,
		audit: audit.NewService(audit.NewPostgresStore(pool), audit.Options{Logger: slog.New(slog.DiscardHandler)}),
		warn:  warn,
	}, nil
}

// lookup returns the user named username.
func (t *adminTool) lookup(ctx context.Context, username string) (auth.User, error) {
	user, _, err := t.users.UserByUsername(ctx, username)
	if errors.Is(err, auth.ErrNotFound) {
		return auth.User{}, fmt.Errorf("no user is named %q", username)
	}
	if err != nil {
		return auth.User{}, fmt.Errorf("look up user %q: %w", username, err)
	}
	return user, nil
}

// resetTwoFactor turns off two-factor for a user, deletes their recovery
// codes, and ends their sessions.
func (t *adminTool) resetTwoFactor(ctx context.Context, username string, stdout io.Writer) error {
	user, err := t.lookup(ctx, username)
	if err != nil {
		return err
	}
	if err := t.authn.ResetTwoFactor(ctx, auth.User{Username: commandLineActor}, user.ID); err != nil {
		return fmt.Errorf("reset two-factor authentication: %w", err)
	}
	summary := "Reset two-factor authentication for user %q from the command line"
	if !user.TwoFactorEnabled {
		summary += " (it was already off)"
	}
	t.record(ctx, "user.two_factor_reset", user, summary, user.Username)

	if user.TwoFactorEnabled {
		_, _ = fmt.Fprintf(stdout, "Turned off two-factor authentication for user %q and deleted their recovery codes.\n", user.Username)
	} else {
		_, _ = fmt.Fprintf(stdout, "Two-factor authentication was already off for user %q.\n", user.Username)
	}
	_, _ = fmt.Fprintln(stdout, "They were signed out everywhere and can now sign in with their password alone.")
	if required, err := t.authn.TwoFactorRequired(ctx); err == nil && required {
		_, _ = fmt.Fprintln(stdout, "Two-factor is required for all users, so they must set it up again right after signing in.")
	}
	return nil
}

// resetPassword gives a user a new random password, ends their sessions,
// and prints the password.
func (t *adminTool) resetPassword(ctx context.Context, username string, stdout io.Writer) error {
	user, err := t.lookup(ctx, username)
	if err != nil {
		return err
	}
	password := newRandomPassword()
	if err := t.authn.ResetPassword(ctx, user.ID, password, nil); err != nil {
		return fmt.Errorf("reset the password: %w", err)
	}
	t.record(ctx, "user.password_reset", user, "Reset the password of user %q from the command line", user.Username)

	_, _ = fmt.Fprintf(stdout, "New password for user %q:\n\n    %s\n\n", user.Username, password)
	_, _ = fmt.Fprintln(stdout, "It is shown only this once. They were signed out everywhere; after signing in,")
	_, _ = fmt.Fprintln(stdout, "change it under Account and security.")
	if user.TwoFactorEnabled {
		_, _ = fmt.Fprintf(stdout, "Two-factor authentication is still on; if their codes are lost too, also run\n"+
			"\"flowalyzer admin %s %s\".\n", cmdResetTwoFactor, user.Username)
	}
	return nil
}

// record writes an audit entry for a change made from the command line. The
// change has already been made, so a failure is reported as a warning.
func (t *adminTool) record(ctx context.Context, action string, user auth.User, format string, args ...any) {
	// An interrupt must not keep a change that was made out of the log.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), adminAuditTimeout)
	defer cancel()
	err := t.audit.Record(ctx, audit.Entry{
		ActorName:  commandLineActor,
		Action:     action,
		TargetType: "user",
		TargetID:   strconv.FormatInt(user.ID, 10),
		Summary:    fmt.Sprintf(format, args...),
	})
	if err != nil {
		_, _ = fmt.Fprintf(t.warn, "warning: the change was made, but it could not be recorded in the audit log: %v\n", err)
	}
}

// newRandomPassword returns a password with about 130 bits of randomness,
// made of upper-case letters and digits so it is easy to copy and type.
func newRandomPassword() string {
	return rand.Text()
}
