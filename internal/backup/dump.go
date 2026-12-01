package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jlbyh2o/Eddymeter/internal/auth"
	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/tlscert"
	"github.com/jlbyh2o/Eddymeter/internal/version"
)

// Create writes a backup of the current configuration, with its secrets
// encrypted under passphrase. It returns the file and its summary.
func (s *Service) Create(ctx context.Context, passphrase string) ([]byte, Summary, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return nil, Summary{}, err
	}
	if !s.mu.TryLock() {
		return nil, Summary{}, ErrBusy
	}
	defer s.mu.Unlock()

	data, sec, err := s.dump(ctx)
	if err != nil {
		return nil, Summary{}, err
	}
	now := s.now().UTC().Truncate(time.Second) // As written in the file.
	raw, err := seal(data, sec, passphrase, version.Version, now)
	if err != nil {
		return nil, Summary{}, err
	}
	return raw, summarize(header{Version: Version, EddymeterVersion: version.Version, CreatedAt: now}, data), nil
}

// dump reads the configuration in one read-only transaction, so the backup
// is consistent, and decrypts its secrets.
func (s *Service) dump(ctx context.Context) (*Data, *Secrets, error) {
	cur := s.settings.Get()
	data := &Data{
		Settings:     cur,
		Users:        []User{},
		Devices:      []Device{},
		SubnetLabels: []SubnetLabel{},
		SavedViews:   []SavedView{},
	}
	sec := &Secrets{
		TOTP:              map[int64][]byte{},
		SNMP:              map[uint32]SNMPSecrets{},
		MaxMindLicenseKey: cur.ReferenceData.MaxMindLicenseKey,
		IPinfoToken:       cur.ReferenceData.IPinfoToken,
		IP2LocationToken:  cur.ReferenceData.IP2LocationToken,
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error {
			for _, step := range []func(context.Context, pgx.Tx, *Data, *Secrets) error{
				s.dumpUsers, s.dumpDevices, dumpDismissedPrefixes, dumpLabels, dumpViews, dumpPolicy, dumpSequences,
			} {
				if err := step(ctx, tx, data, sec); err != nil {
					return err
				}
			}
			return nil
		})
	if err != nil {
		return nil, nil, err
	}

	stored, ok, err := tlscert.NewPostgresStore(s.pool, s.box).Load(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read the TLS certificate: %w", err)
	}
	if ok && !stored.SelfSigned && stored.CertificatePEM != "" {
		if stored.KeyError != nil || stored.PrivateKeyPEM == "" {
			return nil, nil, invalid("The uploaded TLS certificate's private key can't be decrypted with this server's encryption key. Upload the certificate again, then back up.")
		}
		data.TLSCertificate = &TLSCertificate{CertificatePEM: stored.CertificatePEM}
		sec.TLSPrivateKey = stored.PrivateKeyPEM
	}
	return data, sec, nil
}

func (s *Service) dumpUsers(ctx context.Context, tx pgx.Tx, data *Data, sec *Secrets) error {
	rows, err := tx.Query(ctx, `
		SELECT id, username, display_name, role, password_hash, created_at, updated_at, last_login_at,
		       totp_secret, totp_enabled_at, totp_last_step
		FROM users ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read users: %w", err)
	}
	byID := map[int64]int{}
	for rows.Next() {
		var (
			u        User
			sealed   []byte
			enabled  *time.Time
			lastStep int64
		)
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.PasswordHash,
			&u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt, &sealed, &enabled, &lastStep); err != nil {
			rows.Close()
			return fmt.Errorf("read users: %w", err)
		}
		if sealed != nil {
			key, err := s.box.Open(sealed, auth.TOTPSecretLabel(u.ID))
			if err != nil {
				rows.Close()
				return invalid("The two-factor key of user %q can't be decrypted with this server's encryption key. Reset the user's two-factor authentication, then back up.", u.Username)
			}
			sec.TOTP[u.ID] = key
			u.TwoFactor = &TwoFactor{EnabledAt: enabled, LastStep: lastStep, RecoveryCodes: []RecoveryCode{}}
		}
		byID[u.ID] = len(data.Users)
		data.Users = append(data.Users, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read users: %w", err)
	}

	rows, err = tx.Query(ctx, "SELECT user_id, code_hash, used_at FROM recovery_codes ORDER BY user_id, code_hash")
	if err != nil {
		return fmt.Errorf("read recovery codes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			userID int64
			code   RecoveryCode
		)
		if err := rows.Scan(&userID, &code.Hash, &code.UsedAt); err != nil {
			return fmt.Errorf("read recovery codes: %w", err)
		}
		i, ok := byID[userID]
		if !ok || data.Users[i].TwoFactor == nil {
			continue // Codes left over from turning two-factor off.
		}
		data.Users[i].TwoFactor.RecoveryCodes = append(data.Users[i].TwoFactor.RecoveryCodes, code)
	}
	return rows.Err()
}

func (s *Service) dumpDevices(ctx context.Context, tx pgx.Tx, data *Data, sec *Secrets) error {
	rows, err := tx.Query(ctx, `
		SELECT id, host(address), name, status, vendor_hint, direction_from, protocol, first_seen, last_seen, created_at, updated_at
		FROM devices ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read devices: %w", err)
	}
	byID := map[uint32]int{}
	for rows.Next() {
		var (
			d  Device
			id int64
		)
		if err := rows.Scan(&id, &d.Address, &d.Name, &d.Status, &d.VendorHint, &d.DirectionFrom, &d.Protocol,
			&d.FirstSeen, &d.LastSeen, &d.CreatedAt, &d.UpdatedAt); err != nil {
			rows.Close()
			return fmt.Errorf("read devices: %w", err)
		}
		if d.DirectionFrom == string(devices.DirectionFromInterfaces) {
			d.DirectionFrom = "" // The default, left out of the file.
		}
		d.ID = uint32(id) //nolint:gosec // The schema keeps IDs positive 32-bit integers.
		d.Interfaces = []Interface{}
		byID[d.ID] = len(data.Devices)
		data.Devices = append(data.Devices, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read devices: %w", err)
	}

	rows, err = tx.Query(ctx, `
		SELECT device_id, ifindex, name, snmp_name, snmp_description, snmp_speed,
		       coalesce(role, ''), coalesce(role_source, ''), coalesce(suggested_role, ''), suggestion_reason,
		       flows, bytes, public_bytes, private_bytes, classified_flows,
		       first_seen, last_seen, created_at, updated_at
		FROM interfaces ORDER BY device_id, ifindex`)
	if err != nil {
		return fmt.Errorf("read interfaces: %w", err)
	}
	for rows.Next() {
		var (
			deviceID int64
			ifIndex  int64
			i        Interface
		)
		if err := rows.Scan(&deviceID, &ifIndex, &i.Name, &i.SNMPName, &i.SNMPDescription, &i.SNMPSpeed,
			&i.Role, &i.RoleSource, &i.SuggestedRole, &i.SuggestionReason,
			&i.Flows, &i.Bytes, &i.PublicBytes, &i.PrivateBytes, &i.ClassifiedFlows,
			&i.FirstSeen, &i.LastSeen, &i.CreatedAt, &i.UpdatedAt); err != nil {
			rows.Close()
			return fmt.Errorf("read interfaces: %w", err)
		}
		i.IfIndex = uint32(ifIndex)              //nolint:gosec // The schema keeps ifIndex within 32 bits.
		if n, ok := byID[uint32(deviceID)]; ok { //nolint:gosec // As above.
			data.Devices[n].Interfaces = append(data.Devices[n].Interfaces, i)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read interfaces: %w", err)
	}

	rows, err = tx.Query(ctx, `
		SELECT device_id, enabled, version, port, coalesce(host(target), ''), community,
		       security_level, username, auth_protocol, auth_key, priv_protocol, priv_key, updated_at
		FROM device_snmp ORDER BY device_id`)
	if err != nil {
		return fmt.Errorf("read SNMP settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deviceID                   int64
			c                          DeviceSNMP
			community, authKey, privKy []byte
		)
		if err := rows.Scan(&deviceID, &c.Enabled, &c.Version, &c.Port, &c.Target, &community,
			&c.SecurityLevel, &c.Username, &c.AuthProtocol, &authKey, &c.PrivProtocol, &privKy, &c.UpdatedAt); err != nil {
			return fmt.Errorf("read SNMP settings: %w", err)
		}
		id := uint32(deviceID) //nolint:gosec // As above.
		n, ok := byID[id]
		if !ok {
			continue
		}
		var ss SNMPSecrets
		for _, f := range []struct {
			name   string
			sealed []byte
			out    *string
		}{
			{"community", community, &ss.Community},
			{"auth_key", authKey, &ss.AuthKey},
			{"priv_key", privKy, &ss.PrivKey},
		} {
			if f.sealed == nil {
				continue
			}
			plain, err := s.box.Open(f.sealed, snmp.SecretLabel(id, f.name))
			if err != nil {
				return invalid("The SNMP credentials of device %q can't be decrypted with this server's encryption key. Enter them again on the device's page, then back up.", deviceLabel(data.Devices[n]))
			}
			*f.out = string(plain)
		}
		data.Devices[n].SNMP = &c
		if ss != (SNMPSecrets{}) {
			sec.SNMP[id] = ss
		}
	}
	return rows.Err()
}

func dumpDismissedPrefixes(ctx context.Context, tx pgx.Tx, data *Data, _ *Secrets) error {
	byID := make(map[uint32]int, len(data.Devices))
	for i, d := range data.Devices {
		byID[d.ID] = i
	}
	rows, err := tx.Query(ctx, "SELECT device_id, prefix::text, dismissed_at FROM device_dismissed_prefixes ORDER BY device_id, prefix")
	if err != nil {
		return fmt.Errorf("read dismissed prefixes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deviceID int64
			p        DismissedPrefix
		)
		if err := rows.Scan(&deviceID, &p.Prefix, &p.DismissedAt); err != nil {
			return fmt.Errorf("read dismissed prefixes: %w", err)
		}
		if n, ok := byID[uint32(deviceID)]; ok { //nolint:gosec // The schema keeps IDs positive 32-bit integers.
			data.Devices[n].DismissedPrefixes = append(data.Devices[n].DismissedPrefixes, p)
		}
	}
	return rows.Err()
}

func deviceLabel(d Device) string {
	if d.Name != "" {
		return d.Name
	}
	return d.Address
}

func dumpLabels(ctx context.Context, tx pgx.Tx, data *Data, _ *Secrets) error {
	rows, err := tx.Query(ctx, "SELECT id, name, description, internal, created_at, updated_at FROM subnet_labels ORDER BY id")
	if err != nil {
		return fmt.Errorf("read subnet labels: %w", err)
	}
	byID := map[int32]int{}
	for rows.Next() {
		var (
			l        SubnetLabel
			internal bool
		)
		if err := rows.Scan(&l.ID, &l.Name, &l.Description, &internal, &l.CreatedAt, &l.UpdatedAt); err != nil {
			rows.Close()
			return fmt.Errorf("read subnet labels: %w", err)
		}
		if !internal {
			l.Internal = &internal // Internal, the default, is left out of the file.
		}
		l.CIDRs = []string{}
		byID[l.ID] = len(data.SubnetLabels)
		data.SubnetLabels = append(data.SubnetLabels, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read subnet labels: %w", err)
	}

	rows, err = tx.Query(ctx, "SELECT label_id, cidr::text FROM subnet_label_cidrs ORDER BY label_id, cidr")
	if err != nil {
		return fmt.Errorf("read subnet label networks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   int32
			cidr string
		)
		if err := rows.Scan(&id, &cidr); err != nil {
			return fmt.Errorf("read subnet label networks: %w", err)
		}
		if n, ok := byID[id]; ok {
			data.SubnetLabels[n].CIDRs = append(data.SubnetLabels[n].CIDRs, cidr)
		}
	}
	return rows.Err()
}

func dumpViews(ctx context.Context, tx pgx.Tx, data *Data, _ *Secrets) error {
	rows, err := tx.Query(ctx, "SELECT id, owner_id, name, shared, state, created_at, updated_at FROM saved_views ORDER BY id")
	if err != nil {
		return fmt.Errorf("read saved views: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			v     SavedView
			state []byte
		)
		if err := rows.Scan(&v.ID, &v.OwnerID, &v.Name, &v.Shared, &state, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return fmt.Errorf("read saved views: %w", err)
		}
		v.State = json.RawMessage(state)
		data.SavedViews = append(data.SavedViews, v)
	}
	return rows.Err()
}

func dumpPolicy(ctx context.Context, tx pgx.Tx, data *Data, _ *Secrets) error {
	var raw []byte
	err := tx.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", auth.RequireTwoFactorKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the two-factor policy: %w", err)
	}
	if json.Unmarshal(raw, &data.RequireTwoFactor) != nil {
		data.RequireTwoFactor = true // As auth does: a damaged value keeps it required.
	}
	return nil
}

// sequenceTables are the tables whose ID sequences a backup keeps.
var sequenceTables = []string{"users", "devices", "subnet_labels", "saved_views"}

// sequenceLimits are the largest IDs of the tables in sequenceTables: their
// ID columns are integer or bigint.
var sequenceLimits = map[string]int64{
	"users": math.MaxInt64, "devices": math.MaxInt32, "subnet_labels": math.MaxInt32, "saved_views": math.MaxInt64,
}

func dumpSequences(ctx context.Context, tx pgx.Tx, data *Data, _ *Secrets) error {
	data.IDSequences = map[string]int64{}
	for _, table := range sequenceTables {
		var last *int64
		err := tx.QueryRow(ctx, "SELECT pg_sequence_last_value(pg_get_serial_sequence($1, 'id')::regclass)", table).Scan(&last)
		if err != nil {
			return fmt.Errorf("read the %s ID sequence: %w", table, err)
		}
		if last != nil {
			data.IDSequences[table] = *last
		}
	}
	return nil
}
