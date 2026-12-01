package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/auth"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
	"github.com/jlbyh2o/Eddymeter/internal/tlscert"
	"github.com/jlbyh2o/Eddymeter/internal/wizard"
)

// tempDatabase creates an empty, migrated database of its own, dropped when
// the test ends. A restore replaces whole tables, so it can't share the
// test database with other packages' tests.
func tempDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("EDDYMETER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("EDDYMETER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "backup_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("cannot create a test database: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

func newBox(t *testing.T) *secrets.Box {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secrets.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// install is an Eddymeter install's backup service and what it depends on.
type install struct {
	pool     *pgxpool.Pool
	box      *secrets.Box
	settings *settings.Service
	svc      *Service
	reloaded int
}

func newInstall(t *testing.T) *install {
	t.Helper()
	in := &install{pool: tempDatabase(t), box: newBox(t)}
	in.settings = settings.New(settings.Options{Store: settings.NewPostgresStore(in.pool), Secrets: in.box})
	if err := in.settings.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	in.svc = New(Options{
		Pool: in.pool, Box: in.box, Settings: in.settings,
		Reload: func(context.Context) error { in.reloaded++; return nil },
	})
	return in
}

func (in *install) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := in.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (in *install) seal(t *testing.T, plain string, ad []byte) []byte {
	t.Helper()
	sealed, err := in.box.Seal([]byte(plain), ad)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

var (
	testTOTPKey = "0123456789abcdefghij"
	testCodes   = [][]byte{bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)}
)

// populate fills an install with one of everything a backup holds.
func populate(t *testing.T, in *install) {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword("a long admin password", auth.Params{Memory: 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	in.exec(t, `INSERT INTO users (username, display_name, password_hash, role, created_at, updated_at,
	                               last_login_at, totp_secret, totp_enabled_at, totp_last_step)
	            VALUES ('alice', 'Alice A.', $1, 'admin', now(), now(), now(), NULL, now(), 4242)`, hash)
	in.exec(t, `INSERT INTO users (username, password_hash, role, created_at, updated_at)
	            VALUES ('victor', $1, 'viewer', now(), now())`, hash)
	in.exec(t, "DELETE FROM users WHERE username = 'victor'") // Leaves a gap in the IDs.
	in.exec(t, `INSERT INTO users (username, password_hash, role, created_at, updated_at)
	            VALUES ('vera', $1, 'viewer', now(), now())`, hash)
	var alice, vera int64
	if err := in.pool.QueryRow(ctx, "SELECT id FROM users WHERE username = 'alice'").Scan(&alice); err != nil {
		t.Fatal(err)
	}
	if err := in.pool.QueryRow(ctx, "SELECT id FROM users WHERE username = 'vera'").Scan(&vera); err != nil {
		t.Fatal(err)
	}
	in.exec(t, "UPDATE users SET totp_secret = $2 WHERE id = $1", alice, in.seal(t, testTOTPKey, auth.TOTPSecretLabel(alice)))
	in.exec(t, "INSERT INTO recovery_codes (user_id, code_hash, used_at) VALUES ($1, $2, NULL), ($1, $3, now())",
		alice, testCodes[0], testCodes[1])
	in.exec(t, "INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at) VALUES ('\\x01', $1, now(), now(), now() + interval '1 day')", alice)

	// Devices 2 and 3; 1 and 4 were deleted.
	for _, addr := range []string{"192.0.2.9", "192.0.2.1", "2001:db8::1", "192.0.2.10"} {
		in.exec(t, `INSERT INTO devices (address, status, first_seen, last_seen, created_at, updated_at)
		            VALUES ($1, 'pending', now(), now(), now(), now())`, addr)
	}
	in.exec(t, "DELETE FROM devices WHERE id IN (1, 4)")
	in.exec(t, "UPDATE devices SET name = 'edge', status = 'approved', vendor_hint = 'MikroTik', protocol = 'IPFIX' WHERE id = 2")
	in.exec(t, "UPDATE devices SET status = 'ignored' WHERE id = 3")
	in.exec(t, `INSERT INTO interfaces (device_id, ifindex, name, snmp_name, snmp_description, snmp_speed,
	                                    role, role_source, suggested_role, suggestion_reason, flows, bytes,
	                                    public_bytes, private_bytes, classified_flows, first_seen, last_seen,
	                                    created_at, updated_at)
	            VALUES (2, 1, 'Uplink', 'ether1', 'ISP', 1000000000, 'wan', 'manual', 'wan', 'public traffic',
	                    10, 2000, 1500, 500, 10, now(), now(), now(), now()),
	                   (2, 2, '', 'ether2', NULL, NULL, 'lan', 'suggested', 'lan', 'private traffic',
	                    5, 100, 0, 100, 5, now(), now(), now(), now()),
	                   (2, 7, '', 'sfp1', NULL, NULL, NULL, NULL, NULL, '', 0, 0, 0, 0, 0, NULL, NULL, now(), now())`)
	in.exec(t, `INSERT INTO device_snmp (device_id, enabled, version, port, target, community, security_level,
	                                     username, auth_protocol, auth_key, priv_protocol, priv_key, updated_at)
	            VALUES (2, true, 'v3', 1161, '192.0.2.2', NULL, 'authPriv', 'poller', 'SHA-256', $1, 'AES', $2, now())`,
		in.seal(t, "auth-key-123", snmp.SecretLabel(2, "auth_key")), in.seal(t, "priv-key-456", snmp.SecretLabel(2, "priv_key")))
	in.exec(t, `INSERT INTO device_snmp (device_id, enabled, version, community, updated_at)
	            VALUES (3, false, 'v2c', $1, now())`, in.seal(t, "community-3", snmp.SecretLabel(3, "community")))

	in.exec(t, `INSERT INTO subnet_labels (name, name_key, description, created_at, updated_at)
	            VALUES ('Gone', 'gone', '', now(), now())`)
	in.exec(t, "DELETE FROM subnet_labels")
	in.exec(t, `INSERT INTO subnet_labels (name, name_key, description, created_at, updated_at)
	            VALUES ('Accounting', 'accounting', 'Second floor', now(), now())`)
	in.exec(t, "INSERT INTO subnet_label_cidrs (cidr, label_id) VALUES ('10.0.20.0/24', 2), ('2001:db8:20::/48', 2)")

	in.exec(t, `INSERT INTO saved_views (name, name_key, owner_id, shared, state, created_at, updated_at)
	            VALUES ('Mine', 'mine', $1, false, '{"version":1,"search":{"g":"internal.host"}}', now(), now()),
	                   ('Shared', 'shared', $2, true, '{"version":1,"search":{"f":"bytes > 1000 and service = https","r":"7d"}}', now(), now()),
	                   ('Orphan', 'orphan', NULL, true, '{"version":1,"search":{}}', now(), now())`, alice, vera)

	if _, err := in.settings.SetOrganization(ctx, settings.Organization{Name: "Example Co", TimeZone: "America/Denver"}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.settings.SetRetention(ctx, settings.Retention{FlowDays: 14, HourlyDays: 400}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.settings.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceMaxMind, MaxMindAccountID: "12345", MaxMindLicenseKey: "license_key_abc",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.settings.SetAudit(ctx, settings.Audit{RetentionDays: 120}); err != nil {
		t.Fatal(err)
	}
	if err := auth.NewPostgresStore(in.pool).SetRequireTwoFactor(ctx, true); err != nil {
		t.Fatal(err)
	}

	// An uploaded certificate, with the self-signed one kept as fallback.
	certs := tlscert.NewManager(tlscert.NewPostgresStore(in.pool, in.box), discardLogger())
	if err := certs.Init(ctx); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := tlscert.Generate([]string{"flows.example.com"}, []net.IP{net.ParseIP("192.0.2.5")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := certs.Upload(ctx, certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)

	file, summary, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if summary.Users != 2 || summary.Admins != 1 || summary.Devices != 2 || summary.Interfaces != 3 ||
		summary.SNMPDevices != 2 || summary.SubnetLabels != 1 || summary.SavedViews != 3 || !summary.TLSCertificate {
		t.Errorf("summary = %+v", summary)
	}
	for _, secret := range []string{testTOTPKey, "auth-key-123", "priv-key-456", "community-3", "license_key_abc", "PRIVATE KEY"} {
		if bytes.Contains(file, []byte(secret)) {
			t.Errorf("the backup contains %q in plaintext", secret)
		}
	}

	dst := newInstall(t)
	// A device recorded on the new install before the restore is replaced.
	dst.exec(t, `INSERT INTO devices (address, status, first_seen, last_seen, created_at, updated_at)
	             VALUES ('198.51.100.1', 'pending', now(), now(), now(), now())`)
	checked, err := dst.svc.Check(ctx, file, testPassphrase)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !reflect.DeepEqual(checked, summary) {
		t.Errorf("Check summary = %+v, want %+v", checked, summary)
	}
	if _, err := dst.svc.Check(ctx, file, "not the passphrase"); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("Check with a wrong passphrase: %v", err)
	}
	if _, err := dst.svc.Restore(ctx, file, testPassphrase); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if dst.reloaded != 1 {
		t.Errorf("Reload was called %d times", dst.reloaded)
	}

	// Backing up the restored install gives the same configuration.
	_, wantData, wantSec, err := open(file, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := dst.svc.Create(ctx, "another passphrase")
	if err != nil {
		t.Fatalf("Create after restore: %v", err)
	}
	_, gotData, gotSec, err := open(again, "another passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if diff := jsonDiff(gotData, wantData); diff != "" {
		t.Errorf("restored data differs:\n%s", diff)
	}
	if diff := jsonDiff(gotSec, wantSec); diff != "" {
		t.Errorf("restored secrets differ:\n%s", diff)
	}

	// The running settings service has the restored settings, secrets
	// included, and so does a fresh one reading the database.
	got := dst.settings.Get()
	if got.Organization.Name != "Example Co" || got.Retention.FlowDays != 14 || got.ReferenceData.MaxMindLicenseKey != "license_key_abc" {
		t.Errorf("running settings = %+v", got)
	}
	fresh := settings.New(settings.Options{Store: settings.NewPostgresStore(dst.pool), Secrets: dst.box})
	if err := fresh.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !fresh.Get().Equal(src.settings.Get()) {
		t.Errorf("stored settings = %+v, want %+v", fresh.Get(), src.settings.Get())
	}

	// Secrets are encrypted with the new install's key, not the old one's.
	var sealed []byte
	if err := dst.pool.QueryRow(ctx, "SELECT totp_secret FROM users WHERE username = 'alice'").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	var alice int64
	_ = dst.pool.QueryRow(ctx, "SELECT id FROM users WHERE username = 'alice'").Scan(&alice)
	if key, err := dst.box.Open(sealed, auth.TOTPSecretLabel(alice)); err != nil || string(key) != testTOTPKey {
		t.Errorf("TOTP key with the new key = %q, %v", key, err)
	}
	if _, err := src.box.Open(sealed, auth.TOTPSecretLabel(alice)); err == nil {
		t.Error("the restored TOTP key opens with the old install's key")
	}
	stored, ok, err := tlscert.NewPostgresStore(dst.pool, dst.box).Load(ctx)
	if err != nil || !ok || stored.KeyError != nil || stored.SelfSigned || !strings.Contains(stored.PrivateKeyPEM, "PRIVATE KEY") {
		t.Errorf("restored certificate = %+v, %v, %v", stored, ok, err)
	}

	// Setup is complete, sessions are gone, and new IDs follow the
	// restored ones.
	w := wizard.New(wizard.Options{Store: settings.NewPostgresStore(dst.pool)})
	if err := w.Load(ctx); err != nil || !w.State().Completed() {
		t.Errorf("wizard state = %+v, %v", w.State(), err)
	}
	var sessions int
	_ = dst.pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&sessions)
	if sessions != 0 {
		t.Errorf("%d sessions restored", sessions)
	}
	var nextDevice int64
	if err := dst.pool.QueryRow(ctx, `INSERT INTO devices (address, status, first_seen, last_seen, created_at, updated_at)
	             VALUES ('198.51.100.2', 'pending', now(), now(), now(), now()) RETURNING id`).Scan(&nextDevice); err != nil {
		t.Fatal(err)
	}
	if nextDevice != 5 {
		t.Errorf("a new device got ID %d, want 5: IDs of deleted devices are never reused", nextDevice)
	}

	// Once restored, setup is complete and nothing more can be restored.
	if _, err := dst.svc.Restore(ctx, file, testPassphrase); !errors.Is(err, ErrSetupComplete) {
		t.Errorf("second Restore: %v, want ErrSetupComplete", err)
	}
	if _, err := dst.svc.Check(ctx, file, testPassphrase); !errors.Is(err, ErrSetupComplete) {
		t.Errorf("Check after restoring: %v, want ErrSetupComplete", err)
	}
}

func TestRestoreRollsBack(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)
	file, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}

	dst := newInstall(t)
	dst.settings.AddApplier(func(_ context.Context, old, next settings.Settings) error {
		if old.Retention != next.Retention {
			return errors.New("ClickHouse is unavailable")
		}
		return nil
	})
	if _, err := dst.svc.Restore(ctx, file, testPassphrase); err == nil {
		t.Fatal("Restore succeeded despite a failing applier")
	}
	for _, table := range []string{"users", "devices", "subnet_labels", "saved_views"} {
		var n int
		if err := dst.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d rows in %s after a failed restore", n, table)
		}
	}
	if dst.settings.Get().Organization.Name != "" || dst.reloaded != 0 {
		t.Errorf("a failed restore changed the running settings or reloaded components")
	}
}

func TestRestoreRefusedAfterSetup(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)
	file, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	// The source install has accounts.
	if _, err := src.svc.Restore(ctx, file, testPassphrase); !errors.Is(err, ErrSetupComplete) {
		t.Errorf("Restore on a set-up install: %v, want ErrSetupComplete", err)
	}
}

func TestCreateUndecryptable(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)
	other := newBox(t)
	src.exec(t, "UPDATE device_snmp SET community = $1 WHERE device_id = 3",
		func() []byte { b, _ := other.Seal([]byte("x"), snmp.SecretLabel(3, "community")); return b }())
	_, _, err := src.svc.Create(ctx, testPassphrase)
	var v *ValidationError
	if !errors.As(err, &v) || !strings.Contains(v.Message, "SNMP credentials") {
		t.Errorf("Create: %v, want a message about the SNMP credentials", err)
	}
	if _, _, err := src.svc.Create(ctx, "short"); !errors.As(err, &v) {
		t.Errorf("Create with a short passphrase: %v", err)
	}
}

func jsonDiff(got, want any) string {
	g, _ := json.MarshalIndent(got, "", " ")
	w, _ := json.MarshalIndent(want, "", " ")
	if bytes.Equal(g, w) {
		return ""
	}
	gl, wl := strings.Split(string(g), "\n"), strings.Split(string(w), "\n")
	var out []string
	for i := 0; i < max(len(gl), len(wl)); i++ {
		var a, b string
		if i < len(gl) {
			a = gl[i]
		}
		if i < len(wl) {
			b = wl[i]
		}
		if a != b {
			out = append(out, "got:  "+a, "want: "+b)
		}
	}
	return strings.Join(out, "\n")
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestRestoreKeepsPortsThatCantOpen(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)
	if _, err := src.settings.SetCollection(ctx, settings.Collection{
		ListenAddrs: []string{"192.0.2.77:2055"}, SFlowListenAddrs: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	file, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}

	dst := newInstall(t)
	before := dst.settings.Get().Collection
	// Like the collector, which can't listen on another server's address.
	dst.settings.AddApplier(func(_ context.Context, _, next settings.Settings) error {
		if slices.Contains(next.Collection.ListenAddrs, "192.0.2.77:2055") {
			return settings.FieldError("listen_addrs", "192.0.2.77:2055: the address isn't on this server.")
		}
		return nil
	})
	summary, err := dst.svc.Restore(ctx, file, testPassphrase)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(summary.Warnings) != 1 || !strings.Contains(summary.Warnings[0], "the address isn't on this server") {
		t.Errorf("warnings = %q", summary.Warnings)
	}
	got := dst.settings.Get()
	if !slices.Equal(got.Collection.ListenAddrs, before.ListenAddrs) || got.Organization.Name != "Example Co" {
		t.Errorf("settings after restoring = %+v", got)
	}
}

// The traffic direction setting and the subnet label internal flag are
// written only when they aren't the default, so a backup of defaults has the
// layout of backups from before they existed, and restores with defaults.
func TestDirectionSettingAndInternalFlag(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)

	old, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, data, sec, err := open(old, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"direction_from"`)) || bytes.Contains(raw, []byte(`"internal"`)) {
		t.Fatalf("a backup of defaults has the new members: %s", raw)
	}
	dst := newInstall(t)
	if _, err := dst.svc.Restore(ctx, old, testPassphrase); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	checkDirectionAndInternal(t, dst, "interfaces", true)

	// Settings other than the defaults survive a round trip.
	src.exec(t, "UPDATE devices SET direction_from = 'addresses' WHERE id = 2")
	src.exec(t, "UPDATE subnet_labels SET internal = false")
	file, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	dst = newInstall(t)
	if _, err := dst.svc.Restore(ctx, file, testPassphrase); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	checkDirectionAndInternal(t, dst, "addresses", false)

	// An unknown setting is rejected.
	data.Devices[0].DirectionFrom = "ports"
	sealed, err := seal(data, sec, testPassphrase, "1.2.3", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var v *ValidationError
	if _, err := newInstall(t).svc.Check(ctx, sealed, testPassphrase); !errors.As(err, &v) || !strings.Contains(v.Message, "traffic direction") {
		t.Errorf("Check of an unknown direction setting: %v", err)
	}
}

func checkDirectionAndInternal(t *testing.T, in *install, wantDirection string, wantInternal bool) {
	t.Helper()
	ctx := context.Background()
	var dir string
	if err := in.pool.QueryRow(ctx, "SELECT direction_from FROM devices WHERE id = 2").Scan(&dir); err != nil {
		t.Fatal(err)
	}
	var internal bool
	if err := in.pool.QueryRow(ctx, "SELECT internal FROM subnet_labels WHERE name = 'Accounting'").Scan(&internal); err != nil {
		t.Fatal(err)
	}
	if dir != wantDirection || internal != wantInternal {
		t.Errorf("restored direction %q, internal %v; want %q, %v", dir, internal, wantDirection, wantInternal)
	}
}

// Dismissed prefixes are left out of a backup when there are none, as in
// backups from before they existed, and survive a round trip otherwise.
func TestDismissedPrefixes(t *testing.T) {
	ctx := context.Background()
	src := newInstall(t)
	populate(t, src)
	old, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, data, sec, err := open(old, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(data); bytes.Contains(raw, []byte(`"dismissed_prefixes"`)) {
		t.Fatalf("a backup without dismissed prefixes has the member: %s", raw)
	}

	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	src.exec(t, `INSERT INTO device_dismissed_prefixes (device_id, prefix, dismissed_at)
	             VALUES (2, '2001:db8:1:2::/64', $1), (2, '2001:db8:1:1::/64', $1), (3, '2001:db8:3::/64', $1)`, at)
	file, _, err := src.svc.Create(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	dst := newInstall(t)
	if _, err := dst.svc.Restore(ctx, file, testPassphrase); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	rows, err := dst.pool.Query(ctx, "SELECT device_id, prefix::text, dismissed_at FROM device_dismissed_prefixes ORDER BY device_id, prefix")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var (
			id     int64
			prefix string
			when   time.Time
		)
		if err := rows.Scan(&id, &prefix, &when); err != nil {
			t.Fatal(err)
		}
		if !when.Equal(at) {
			t.Errorf("dismissed at %v, want %v", when, at)
		}
		got = append(got, fmt.Sprintf("%d %s", id, prefix))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"2 2001:db8:1:1::/64", "2 2001:db8:1:2::/64", "3 2001:db8:3::/64"}; !slices.Equal(got, want) {
		t.Errorf("restored %v, want %v", got, want)
	}

	// Prefixes are normalized; invalid and repeated ones are rejected.
	for _, tt := range []struct {
		prefixes []string
		want     string
	}{
		{[]string{"2001:db8:1:2::9/64"}, ""},
		{[]string{"2001:db8:1:2::9"}, "not valid"},
		{[]string{"nope"}, "not valid"},
		{[]string{"2001:db8:1:2::/64", "2001:db8:1:2::5/64"}, "listed twice"},
	} {
		data.Devices[0].DismissedPrefixes = nil
		for _, p := range tt.prefixes {
			data.Devices[0].DismissedPrefixes = append(data.Devices[0].DismissedPrefixes, DismissedPrefix{Prefix: p, DismissedAt: at})
		}
		sealed, err := seal(data, sec, testPassphrase, "1.2.3", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		_, err = newInstall(t).svc.Check(ctx, sealed, testPassphrase)
		var v *ValidationError
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("Check(%v): %v", tt.prefixes, err)
		case tt.want != "" && (!errors.As(err, &v) || !strings.Contains(v.Message, tt.want)):
			t.Errorf("Check(%v) = %v, want %q", tt.prefixes, err, tt.want)
		}
	}
}
