package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/auth"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/savedviews"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/tlscert"
	"github.com/jlbyh2o/Eddymeter/internal/wizard"
)

// Options configures a Service.
type Options struct {
	// Pool is the PostgreSQL pool. It is required.
	Pool *pgxpool.Pool
	// Box encrypts secrets at rest; it is required.
	Box *secrets.Box
	// Settings is the running settings service. Restore replaces its
	// settings, applying them to the running components. It is required.
	Settings *settings.Service
	// Reload is called after a restore is committed, to load the restored
	// configuration into running components that cache it, such as the
	// device and interface tables, subnet labels, the TLS certificate,
	// and the setup wizard. Its error is logged; the restore stands.
	Reload func(ctx context.Context) error
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// Now defaults to time.Now.
	Now func() time.Time
}

// Service writes and restores configuration backups. It is safe for
// concurrent use; one backup is written, checked, or restored at a time.
type Service struct {
	pool     *pgxpool.Pool
	box      *secrets.Box
	settings *settings.Service
	reload   func(ctx context.Context) error
	log      *slog.Logger
	now      func() time.Time

	// mu allows one operation at a time: each derives a key with Argon2id,
	// which takes tens of megabytes of memory.
	mu sync.Mutex
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Reload == nil {
		opts.Reload = func(context.Context) error { return nil }
	}
	return &Service{
		pool: opts.Pool, box: opts.Box, settings: opts.Settings, reload: opts.Reload,
		log: opts.Logger.With(slog.String("component", "backup")), now: opts.Now,
	}
}

// Check reads a backup with its passphrase and checks it without restoring
// it, returning its summary. Like Restore, it works only on a fresh install
// (ErrSetupComplete).
func (s *Service) Check(ctx context.Context, raw []byte, passphrase string) (Summary, error) {
	if !s.mu.TryLock() {
		return Summary{}, ErrBusy
	}
	defer s.mu.Unlock()
	if err := s.checkFresh(ctx, s.pool); err != nil {
		return Summary{}, err
	}
	h, data, _, err := s.read(raw, passphrase)
	if err != nil {
		return Summary{}, err
	}
	return summarize(h, data), nil
}

// Restore checks a backup and restores it on a fresh install, before the
// first account exists (otherwise ErrSetupComplete). Everything is written
// in one transaction, the settings are applied to the running components,
// and setup is marked as completed; the admin then signs in with an account
// from the backup.
func (s *Service) Restore(ctx context.Context, raw []byte, passphrase string) (Summary, error) {
	if !s.mu.TryLock() {
		return Summary{}, ErrBusy
	}
	defer s.mu.Unlock()
	if err := s.checkFresh(ctx, s.pool); err != nil {
		return Summary{}, err
	}
	h, data, sec, err := s.read(raw, passphrase)
	if err != nil {
		return Summary{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := s.write(ctx, tx, data, sec); err != nil {
		return Summary{}, constraintError(err)
	}
	// The settings are applied to the running components, then saved with
	// the rest when the transaction commits; if it doesn't, they are
	// undone.
	next := data.Settings
	next.ReferenceData.MaxMindLicenseKey = sec.MaxMindLicenseKey
	next.ReferenceData.IPinfoToken = sec.IPinfoToken
	next.ReferenceData.IP2LocationToken = sec.IP2LocationToken
	save := func(ctx context.Context, values map[string]json.RawMessage) error {
		if err := putSettings(ctx, tx, values); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	var warnings []string
	_, err = s.settings.Replace(ctx, next, save)
	if v, ok := errors.AsType[*settings.ValidationError](err); ok && collectionOnly(v) {
		// The flow ports can't be opened here, typically because they
		// name an address of the old server. Keep this server's ports
		// rather than fail the move; the admin can change them later.
		warnings = append(warnings, fmt.Sprintf(
			"The backup's flow ports couldn't be opened on this server (%s), so Eddymeter kept listening on %s. Change them in Settings.",
			strings.Join(slices.Collect(maps.Values(v.Fields)), " "),
			strings.Join(s.settings.Get().Collection.AllListenAddrs(), ", ")))
		next.Collection = s.settings.Get().Collection
		_, err = s.settings.Replace(ctx, next, save)
	}
	if err != nil {
		if _, ok := errors.AsType[*settings.ValidationError](err); ok {
			return Summary{}, invalid("The backup's settings can't be applied: %v. Nothing was restored.", err)
		}
		if _, ok := errors.AsType[*settings.ApplyError](err); ok {
			return Summary{}, invalid("The backup's settings can't be applied, so nothing was restored: %v.", err)
		}
		return Summary{}, err
	}

	summary := summarize(h, data)
	summary.Warnings = warnings
	s.log.Info("restored a configuration backup",
		slog.String("from_version", h.EddymeterVersion), slog.Time("created", h.CreatedAt),
		slog.Int("users", summary.Users), slog.Int("devices", summary.Devices))
	if err := s.reload(context.WithoutCancel(ctx)); err != nil {
		s.log.Error("the backup was restored, but some components could not load it; restart Eddymeter",
			slog.Any("error", err))
	}
	return summary, nil
}

// collectionOnly reports whether a settings error is only about the flow
// listen addresses.
func collectionOnly(v *settings.ValidationError) bool {
	for field := range v.Fields {
		if field != "listen_addrs" && field != "sflow_listen_addrs" {
			return false
		}
	}
	return len(v.Fields) > 0
}

// constraintError turns a write that broke one of the database's rules,
// such as two device names the database considers the same, into a
// ValidationError: the backup can't be restored as it is.
func constraintError(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && strings.HasPrefix(pgErr.Code, "23") {
		return invalid("The backup can't be restored: %v.", err)
	}
	return err
}

// read opens and validates a backup.
func (s *Service) read(raw []byte, passphrase string) (header, *Data, *Secrets, error) {
	h, data, sec, err := open(raw, passphrase)
	if err != nil {
		return header{}, nil, nil, err
	}
	if err := validate(data, sec); err != nil {
		return header{}, nil, nil, err
	}
	return h, data, sec, nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) checkFresh(ctx context.Context, q querier) error {
	var exists bool
	if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrSetupComplete
	}
	return nil
}

// write writes everything except the settings in tx. It locks the tables
// it replaces, so the first admin can't be created meanwhile and no
// device is recorded with an ID the backup uses.
func (s *Service) write(ctx context.Context, tx pgx.Tx, d *Data, sec *Secrets) error {
	// The same lock as creating the first admin, so only one of them wins.
	if _, err := tx.Exec(ctx, "LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	if err := s.checkFresh(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE devices, interfaces, device_snmp IN EXCLUSIVE MODE"); err != nil {
		return err
	}
	// A fresh install has no configuration yet, but may have recorded
	// pending devices; their flows were discarded, so nothing refers to
	// them. Sessions and recovery codes can't exist without users.
	for _, q := range []string{
		"DELETE FROM saved_views", "DELETE FROM sessions", "DELETE FROM recovery_codes",
		"DELETE FROM subnet_labels", "DELETE FROM devices",
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			return fmt.Errorf("clear the configuration: %w", err)
		}
	}

	if err := s.writeUsers(ctx, tx, d, sec); err != nil {
		return err
	}
	if err := s.writeDevices(ctx, tx, d, sec); err != nil {
		return err
	}
	if err := writeLabels(ctx, tx, d); err != nil {
		return err
	}
	if err := writeViews(ctx, tx, d); err != nil {
		return err
	}
	for _, table := range sequenceTables {
		if err := advanceSequence(ctx, tx, table, d.IDSequences[table]); err != nil {
			return err
		}
	}

	policy, _ := json.Marshal(d.RequireTwoFactor)
	now := s.now().UTC()
	state, _ := json.Marshal(wizard.State{Step: wizard.StepDone, Skipped: []wizard.Step{}, CompletedAt: &now})
	if err := putSettings(ctx, tx, map[string]json.RawMessage{
		auth.RequireTwoFactorKey: policy,
		wizard.SettingKey:        state,
	}); err != nil {
		return err
	}
	if d.TLSCertificate != nil {
		err := tlscert.NewPostgresStore(s.pool, s.box).RestoreUploaded(ctx, tx, d.TLSCertificate.CertificatePEM, sec.TLSPrivateKey)
		if err != nil {
			return fmt.Errorf("restore the TLS certificate: %w", err)
		}
	}
	return nil
}

func putSettings(ctx context.Context, tx pgx.Tx, values map[string]json.RawMessage) error {
	for key, value := range values {
		_, err := tx.Exec(ctx, `
			INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, []byte(value))
		if err != nil {
			return fmt.Errorf("save setting %s: %w", key, err)
		}
	}
	return nil
}

func (s *Service) writeUsers(ctx context.Context, tx pgx.Tx, d *Data, sec *Secrets) error {
	for _, u := range d.Users {
		var (
			sealed    []byte
			enabledAt *time.Time
			lastStep  int64
		)
		if u.TwoFactor != nil {
			var err error
			if sealed, err = s.box.Seal(sec.TOTP[u.ID], auth.TOTPSecretLabel(u.ID)); err != nil {
				return err
			}
			enabledAt, lastStep = u.TwoFactor.EnabledAt, u.TwoFactor.LastStep
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at,
			                   last_login_at, totp_secret, totp_enabled_at, totp_last_step)
			OVERRIDING SYSTEM VALUE
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			u.ID, u.Username, u.DisplayName, u.PasswordHash, u.Role, u.CreatedAt, u.UpdatedAt,
			u.LastLoginAt, sealed, enabledAt, lastStep)
		if err != nil {
			return fmt.Errorf("restore user %q: %w", u.Username, err)
		}
		if u.TwoFactor == nil {
			continue
		}
		for _, c := range u.TwoFactor.RecoveryCodes {
			_, err := tx.Exec(ctx, "INSERT INTO recovery_codes (user_id, code_hash, used_at) VALUES ($1, $2, $3)",
				u.ID, c.Hash, c.UsedAt)
			if err != nil {
				return fmt.Errorf("restore the recovery codes of user %q: %w", u.Username, err)
			}
		}
	}
	return nil
}

func (s *Service) writeDevices(ctx context.Context, tx pgx.Tx, d *Data, sec *Secrets) error {
	for _, dev := range d.Devices {
		_, err := tx.Exec(ctx, `
			INSERT INTO devices (id, address, name, status, vendor_hint, direction_from, protocol,
			                     first_seen, last_seen, created_at, updated_at)
			OVERRIDING SYSTEM VALUE
			VALUES ($1, $2::inet, $3, $4, $5, coalesce(nullif($11, ''), 'interfaces'), $6, $7, $8, $9, $10)`,
			int64(dev.ID), dev.Address, dev.Name, dev.Status, dev.VendorHint, dev.Protocol,
			dev.FirstSeen, dev.LastSeen, dev.CreatedAt, dev.UpdatedAt, dev.DirectionFrom)
		if err != nil {
			return fmt.Errorf("restore device %q: %w", deviceLabel(dev), err)
		}
		for _, i := range dev.Interfaces {
			_, err := tx.Exec(ctx, `
				INSERT INTO interfaces (device_id, ifindex, name, snmp_name, snmp_description, snmp_speed,
				                        role, role_source, suggested_role, suggestion_reason,
				                        flows, bytes, public_bytes, private_bytes, classified_flows,
				                        first_seen, last_seen, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''), nullif($8, ''), nullif($9, ''), $10,
				        $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
				int64(dev.ID), int64(i.IfIndex), i.Name, i.SNMPName, i.SNMPDescription, i.SNMPSpeed,
				i.Role, i.RoleSource, i.SuggestedRole, i.SuggestionReason,
				i.Flows, i.Bytes, i.PublicBytes, i.PrivateBytes, i.ClassifiedFlows,
				i.FirstSeen, i.LastSeen, i.CreatedAt, i.UpdatedAt)
			if err != nil {
				return fmt.Errorf("restore interface %d of device %q: %w", i.IfIndex, deviceLabel(dev), err)
			}
		}
		for _, p := range dev.DismissedPrefixes {
			_, err := tx.Exec(ctx, "INSERT INTO device_dismissed_prefixes (device_id, prefix, dismissed_at) VALUES ($1, $2::cidr, $3)",
				int64(dev.ID), p.Prefix, p.DismissedAt)
			if err != nil {
				return fmt.Errorf("restore the dismissed prefixes of device %q: %w", deviceLabel(dev), err)
			}
		}
		if dev.SNMP == nil {
			continue
		}
		c, ss := dev.SNMP, sec.SNMP[dev.ID]
		sealed := map[string][]byte{}
		for field, plain := range map[string]string{"community": ss.Community, "auth_key": ss.AuthKey, "priv_key": ss.PrivKey} {
			if plain == "" {
				continue
			}
			v, err := s.box.Seal([]byte(plain), snmp.SecretLabel(dev.ID, field))
			if err != nil {
				return err
			}
			sealed[field] = v
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO device_snmp (device_id, enabled, version, port, target, community, security_level,
			                         username, auth_protocol, auth_key, priv_protocol, priv_key, updated_at)
			VALUES ($1, $2, $3, $4, nullif($5, '')::inet, $6, $7, $8, $9, $10, $11, $12, $13)`,
			int64(dev.ID), c.Enabled, c.Version, c.Port, c.Target, sealed["community"], c.SecurityLevel,
			c.Username, c.AuthProtocol, sealed["auth_key"], c.PrivProtocol, sealed["priv_key"], c.UpdatedAt)
		if err != nil {
			return fmt.Errorf("restore the SNMP settings of device %q: %w", deviceLabel(dev), err)
		}
	}
	return nil
}

func writeLabels(ctx context.Context, tx pgx.Tx, d *Data) error {
	for _, l := range d.SubnetLabels {
		_, err := tx.Exec(ctx, `
			INSERT INTO subnet_labels (id, name, name_key, description, internal, created_at, updated_at)
			OVERRIDING SYSTEM VALUE
			VALUES ($1, $2, $3, $4, coalesce($7, true), $5, $6)`,
			l.ID, l.Name, labels.NameKey(l.Name), l.Description, l.CreatedAt, l.UpdatedAt, l.Internal)
		if err != nil {
			return fmt.Errorf("restore subnet label %q: %w", l.Name, err)
		}
		for _, cidr := range l.CIDRs {
			if _, err := tx.Exec(ctx, "INSERT INTO subnet_label_cidrs (cidr, label_id) VALUES ($1::cidr, $2)", cidr, l.ID); err != nil {
				return fmt.Errorf("restore subnet label %q: %w", l.Name, err)
			}
		}
	}
	return nil
}

func writeViews(ctx context.Context, tx pgx.Tx, d *Data) error {
	for _, v := range d.SavedViews {
		_, err := tx.Exec(ctx, `
			INSERT INTO saved_views (id, name, name_key, owner_id, shared, state, created_at, updated_at)
			OVERRIDING SYSTEM VALUE
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			v.ID, v.Name, savedviews.NameKey(v.Name), v.OwnerID, v.Shared, []byte(v.State), v.CreatedAt, v.UpdatedAt)
		if err != nil {
			return fmt.Errorf("restore saved view %q: %w", v.Name, err)
		}
	}
	return nil
}

// advanceSequence moves the ID sequence of table past every restored ID and
// past last, the last ID the backed-up install assigned, and never
// backward, so new rows get new IDs and IDs are never reused.
func advanceSequence(ctx context.Context, tx pgx.Tx, table string, last int64) error {
	_, err := tx.Exec(ctx, fmt.Sprintf(`
		SELECT setval(seq, greatest(m, coalesce(pg_sequence_last_value(seq), 0), 1),
		              m > 0 OR pg_sequence_last_value(seq) IS NOT NULL)
		FROM (SELECT pg_get_serial_sequence('%[1]s', 'id')::regclass AS seq,
		             greatest(coalesce((SELECT max(id) FROM %[1]s), 0), $1) AS m) s`, table), last)
	if err != nil {
		return fmt.Errorf("advance the %s ID sequence: %w", table, err)
	}
	return nil
}
