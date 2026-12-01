package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/audit/audittest"
	"github.com/jlbyh2o/Flowalyzer/internal/settings"
)

// auditFixture records audit entries in memory.
type auditFixture struct {
	store *audittest.Store
	svc   *audit.Service
}

func newAuditFixture() *auditFixture {
	store := audittest.NewStore()
	return &auditFixture{store: store, svc: audit.NewService(store, audit.Options{})}
}

func (f *auditFixture) option() Option {
	return WithAudit(slog.New(slog.DiscardHandler), f.svc)
}

// find returns the entries with the given action.
func (f *auditFixture) find(action string) []audit.Entry {
	var out []audit.Entry
	for _, e := range f.store.Entries() {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// one returns the only entry with the given action.
func (f *auditFixture) one(t *testing.T, action string) audit.Entry {
	t.Helper()
	entries := f.find(action)
	if len(entries) != 1 {
		t.Fatalf("%d %s entries, want 1: %+v", len(entries), action, f.store.Entries())
	}
	return entries[0]
}

// noSecrets fails if any entry contains one of the secrets.
func (f *auditFixture) noSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	for _, e := range f.store.Entries() {
		text := strings.Join([]string{e.ActorName, e.Action, e.TargetType, e.TargetID, e.Summary}, "\n")
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("audit entry %s contains a secret: %q", e.Action, e.Summary)
			}
		}
	}
}

func TestAuditRecordsSignInsAndUserChanges(t *testing.T) {
	f := newAuditFixture()
	h, _ := newTestHandlerWithAuth(nil, f.option())
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	first := f.one(t, "user.create")
	if first.ActorName != "admin" || first.ActorID == 0 || first.ClientAddr.String() != "192.0.2.10" ||
		!strings.Contains(first.Summary, "first admin") {
		t.Errorf("setup entry = %+v", first)
	}

	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	created := f.find("user.create")[1]
	if created.ActorName != "admin" || created.TargetType != "user" || created.Summary != `Created user "viewer" with the viewer role` {
		t.Errorf("create entry = %+v", created)
	}

	anon := &client{t: t, h: h}
	expectStatus(t, anon.do(http.MethodPost, "/api/auth/login",
		`{"username":"Viewer","password":"not the password"}`), http.StatusUnauthorized)
	failed := f.one(t, "auth.login_failed")
	if failed.ActorName != "viewer" || failed.ActorID != 0 || failed.ClientAddr.String() != "192.0.2.10" ||
		failed.Summary != "Sign-in failed: wrong password" || failed.TargetType != "user" {
		t.Errorf("failed sign-in entry = %+v", failed)
	}
	// A username no account has may be a password typed in the wrong box,
	// so it isn't kept.
	expectStatus(t, anon.do(http.MethodPost, "/api/auth/login",
		`{"username":"my secret passphrase","password":"x"}`), http.StatusUnauthorized)
	if e := f.find("auth.login_failed"); len(e) != 2 || e[1].ActorName != "" || e[1].Summary != "Sign-in failed: unknown username" {
		t.Errorf("unknown username entries = %+v", e)
	}
	expectStatus(t, anon.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	if e := f.one(t, "auth.login"); e.ActorName != "viewer" || e.ActorID == 0 {
		t.Errorf("sign-in entry = %+v", e)
	}

	users := decode[usersResponse](t, admin.do(http.MethodGet, "/api/users", ""))
	var viewerID int64
	for _, u := range users.Users {
		if u.Username == "viewer" {
			viewerID = u.ID
		}
	}
	path := "/api/users/" + strconv.FormatInt(viewerID, 10)
	expectStatus(t, admin.do(http.MethodPatch, path, `{"role":"admin"}`), http.StatusOK)
	if e := f.one(t, "user.update"); e.Summary != `Updated user "viewer": role set to admin` {
		t.Errorf("update entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodPost, path+"/password", `{"password":"a new secret password"}`), http.StatusNoContent)
	if e := f.one(t, "user.password_reset"); e.Summary != `Reset the password of user "viewer"` {
		t.Errorf("password reset entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNoContent)
	if e := f.one(t, "user.delete"); e.Summary != `Deleted user "viewer"` || e.TargetID != strconv.FormatInt(viewerID, 10) {
		t.Errorf("delete entry = %+v", e)
	}

	// Failed requests are not recorded.
	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNotFound)
	if n := len(f.find("user.delete")); n != 1 {
		t.Errorf("%d delete entries after a failed delete, want 1", n)
	}

	// The deleted user's entries keep their name.
	page := decode[auditPageJSON](t, admin.do(http.MethodGet, "/api/audit-log?actor=VIEWER", ""))
	if len(page.Entries) != 2 || page.Entries[0].Action != "auth.login" || page.Entries[1].Action != "auth.login_failed" {
		t.Errorf("viewer's entries = %+v", page.Entries)
	}
	f.noSecrets(t, adminPassword, viewerPassword, "not the password", "a new secret password", "my secret passphrase")
}

func TestAuditTwoFactor(t *testing.T) {
	a := newAuditFixture()
	f := newTwoFactorFixture(t, a.option())
	admin := f.admin
	secret, _ := f.enroll(t, admin, adminPassword)
	if e := a.one(t, "auth.two_factor_enable"); e.ActorName != "admin" {
		t.Errorf("enable entry = %+v", e)
	}

	c := &client{t: t, h: admin.h}
	signIns := len(a.find("auth.login"))
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusOK)
	if n := len(a.find("auth.login")) - signIns; n != 0 {
		t.Fatalf("a correct password alone was recorded as a sign-in (%d entries)", n)
	}
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login/two-factor", `{"code":"000000"}`), http.StatusBadRequest)
	if e := a.one(t, "auth.login_failed"); e.ActorName != "admin" || e.ActorID != 0 || !strings.Contains(e.Summary, "two-factor") {
		t.Errorf("failed code entry = %+v", e)
	}
	f.clock.advance(time.Minute)
	expectStatus(t, c.do(http.MethodPost, "/api/auth/login/two-factor",
		`{"code":"`+totp(t, secret, f.clock.now())+`"}`), http.StatusOK)
	if e := a.find("auth.login"); len(e) != signIns+1 || e[len(e)-1].ActorName != "admin" ||
		!strings.Contains(e[len(e)-1].Summary, "two-factor") {
		t.Errorf("sign-in entries = %+v", e)
	}

	expectStatus(t, admin.do(http.MethodPut, "/api/auth/two-factor/policy", `{"required":true}`), http.StatusOK)
	if e := a.one(t, "auth.two_factor_policy"); !strings.Contains(e.Summary, "Required") {
		t.Errorf("policy entry = %+v", e)
	}
	a.noSecrets(t, secret, adminPassword)
}

func TestAuditSettingsChanges(t *testing.T) {
	f := newAuditFixture()
	admin, _, _ := setupSettings(t, ServerInfo{}, f.option())

	expectStatus(t, admin.do(http.MethodPut, "/api/settings/retention", `{"flow_days":60,"hourly_days":400}`), http.StatusOK)
	e := f.one(t, "settings.retention")
	if e.Summary != "Changed flow_days: 30 → 60; hourly_days: 365 → 400" || e.TargetType != "settings" || e.TargetID != "retention" {
		t.Errorf("retention entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/reference-data", `{"geo_source":"dbip-lite"}`), http.StatusOK)
	if n := len(f.find("settings.reference_data")); n != 0 {
		t.Errorf("a save that changed nothing was recorded")
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/audit", `{"retention_days":90}`), http.StatusOK)
	if e := f.one(t, "settings.audit"); e.Summary != "Changed retention_days: 365 → 90" {
		t.Errorf("audit entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/audit", `{"retention_days":0}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/updates", `{"check":false}`), http.StatusOK)
	if e := f.one(t, "settings.updates"); e.Summary != "Changed check: true → false" {
		t.Errorf("updates entry = %+v", e)
	}
}

func TestSettingsChangesHideSecrets(t *testing.T) {
	// settingsChanges never shows a value for a setting named like a
	// secret, so a key added to the settings later can't leak.
	for _, name := range []string{"api_key", "license_key", "Password", "token", "community", "client_secret"} {
		if !secretSetting(name) {
			t.Errorf("secretSetting(%q) = false", name)
		}
	}
	for _, name := range []string{"flow_days", "geo_source", "check", "retention_days"} {
		if secretSetting(name) {
			t.Errorf("secretSetting(%q) = true", name)
		}
	}
	old := settings.Defaults()
	next := old.Clone()
	next.Organization.Name = strings.Repeat("x", 300)
	changes := settingsChanges(old, next)
	if len(changes) != 1 || !strings.HasPrefix(changes[0], `name: "" → "xxx`) || len([]rune(changes[0])) > 140 {
		t.Errorf("changes = %q", changes)
	}
}

func TestAuditDevicesAndSNMP(t *testing.T) {
	f := newAuditFixture()
	admin, _, _, id := setupDevices(t, f.option())
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)
	expectStatus(t, admin.do(http.MethodPost, path+"/approve", `{"name":"Edge router"}`), http.StatusOK)
	e := f.one(t, "device.approve")
	if e.Summary != `Approved device `+testExporter.String()+` as "Edge router"` || e.TargetType != "device" ||
		e.TargetID != strconv.FormatUint(uint64(id), 10) {
		t.Errorf("approve entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNoContent)
	if e := f.one(t, "device.delete"); !strings.Contains(e.Summary, `"Edge router"`) {
		t.Errorf("delete entry = %+v", e)
	}

	f = newAuditFixture()
	admin, _, _, snmpPath := setupSNMP(t, f.option())
	expectStatus(t, admin.do(http.MethodPut, snmpPath, v3Request), http.StatusOK)
	e = f.one(t, "snmp.save")
	if !strings.Contains(e.Summary, "new authentication key") || !strings.Contains(e.Summary, "v3") {
		t.Errorf("SNMP entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodPut, snmpPath, `{"version":"v2c","community":"s3cret-community"}`), http.StatusOK)
	expectStatus(t, admin.do(http.MethodPost, snmpPath+"/test", `{"version":"v2c","community":"other-community"}`), http.StatusOK)
	if n := len(f.find("snmp.save")); n != 2 {
		t.Errorf("%d snmp.save entries, want 2 (a test is not a change)", n)
	}
	f.noSecrets(t, "auth-key-123", "priv-key-456", "s3cret-community", "other-community")
}

func TestAuditTLSCertificate(t *testing.T) {
	f := newAuditFixture()
	admin, _ := setupTLSCertificate(t, f.option())
	expectStatus(t, admin.do(http.MethodPut, "/api/tls-certificate", uploadBody(t, "example.com")), http.StatusOK)
	if e := f.one(t, "tls.upload"); !strings.Contains(e.Summary, "CN=example.com") {
		t.Errorf("upload entry = %+v", e)
	}
	expectStatus(t, admin.do(http.MethodPost, "/api/tls-certificate/self-signed", ""), http.StatusOK)
	f.one(t, "tls.revert")
	f.noSecrets(t, "PRIVATE KEY")
}

func TestAuditSharedViews(t *testing.T) {
	f := newAuditFixture()
	_, alice, _ := viewClients(t, f.option())
	personal := createView(t, alice, "Mine", false)
	expectStatus(t, alice.do(http.MethodPatch, viewPath(personal), `{"name":"Still mine"}`), http.StatusOK)
	if n := len(f.store.Entries()); len(f.find("saved_view.create"))+len(f.find("saved_view.update")) != 0 {
		t.Errorf("personal view changes were recorded (%d entries)", n)
	}
	expectStatus(t, alice.do(http.MethodPatch, viewPath(personal), `{"shared":true}`), http.StatusOK)
	if e := f.one(t, "saved_view.share"); e.Summary != `Shared view "Still mine"` || e.ActorName != "alice" {
		t.Errorf("share entry = %+v", e)
	}
	expectStatus(t, alice.do(http.MethodPatch, viewPath(personal), `{"name":"Team","shared":true}`), http.StatusOK)
	if e := f.one(t, "saved_view.update"); e.Summary != `Renamed shared view "Still mine" to "Team"` {
		t.Errorf("update entry = %+v", e)
	}
	expectStatus(t, alice.do(http.MethodPatch, viewPath(personal), `{"shared":false}`), http.StatusOK)
	f.one(t, "saved_view.unshare")
	shared := createView(t, alice, "Shared", true)
	f.one(t, "saved_view.create")
	expectStatus(t, alice.do(http.MethodDelete, viewPath(shared), ""), http.StatusNoContent)
	if e := f.one(t, "saved_view.delete"); e.Summary != `Deleted shared view "Shared"` {
		t.Errorf("delete entry = %+v", e)
	}
	expectStatus(t, alice.do(http.MethodDelete, viewPath(personal), ""), http.StatusNoContent)
	if n := len(f.find("saved_view.delete")); n != 1 {
		t.Errorf("deleting a personal view was recorded")
	}
}

func TestAuditLogAPI(t *testing.T) {
	f := newAuditFixture()
	h, _ := newTestHandlerWithAuth(nil, f.option())
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)

	expectStatus(t, viewer.do(http.MethodGet, "/api/audit-log", ""), http.StatusForbidden)
	expectStatus(t, (&client{t: t, h: h}).do(http.MethodGet, "/api/audit-log", ""), http.StatusUnauthorized)

	// Add older entries directly, to page through.
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 5 {
		err := f.svc.Record(context.Background(), audit.Entry{
			Time: base.Add(time.Duration(i) * time.Hour), ActorName: "admin", Action: "device.rename",
			TargetType: "device", TargetID: strconv.Itoa(i),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	page := decode[auditPageJSON](t, admin.do(http.MethodGet, "/api/audit-log", ""))
	if len(page.Entries) != 8 || page.NextCursor != "" || page.Entries[0].Action != "auth.login" {
		t.Fatalf("all entries = %+v", page)
	}
	if e := page.Entries[0]; e.ActorID == nil || e.ClientAddr != "192.0.2.10" {
		t.Errorf("newest entry = %+v", e)
	}

	var ids []string
	q := url.Values{"action": {"device."}, "limit": {"2"}}
	for range 4 {
		page = decode[auditPageJSON](t, admin.do(http.MethodGet, "/api/audit-log?"+q.Encode(), ""))
		for _, e := range page.Entries {
			ids = append(ids, e.TargetID)
		}
		if page.NextCursor == "" {
			break
		}
		q.Set("cursor", page.NextCursor)
	}
	if strings.Join(ids, ",") != "4,3,2,1,0" {
		t.Errorf("paged device entries = %v, want 4,3,2,1,0", ids)
	}

	q = url.Values{"since": {base.Add(time.Hour).Format(time.RFC3339)}, "until": {base.Add(3 * time.Hour).Format(time.RFC3339)}}
	page = decode[auditPageJSON](t, admin.do(http.MethodGet, "/api/audit-log?"+q.Encode(), ""))
	if len(page.Entries) != 2 || page.Entries[0].TargetID != "2" || page.Entries[1].TargetID != "1" {
		t.Errorf("time range entries = %+v", page.Entries)
	}

	// An offset's "+" may arrive unencoded, as a space.
	page = decode[auditPageJSON](t, admin.do(http.MethodGet, "/api/audit-log?since=2026-01-01T05:00:00+01:00", ""))
	if len(page.Entries) != 4 {
		t.Errorf("%d entries since 04:00 UTC, want 4", len(page.Entries))
	}

	for _, bad := range []string{"since=yesterday", "until=1", "cursor=x", "limit=0", "limit=abc"} {
		expectStatus(t, admin.do(http.MethodGet, "/api/audit-log?"+bad, ""), http.StatusBadRequest)
	}
}

func TestAuditWithoutRecorder(t *testing.T) {
	// Handlers work, and record nothing, without WithAudit.
	admin, _ := setup(t)
	expectStatus(t, admin.do(http.MethodGet, "/api/audit-log", ""), http.StatusNotFound)
}

func TestClientAddr(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.10:50000":          "192.0.2.10",
		"[::ffff:192.0.2.11]:50000": "192.0.2.11",
		"[2001:db8::1%eth0]:443":    "2001:db8::1",
		"2001:db8::2":               "2001:db8::2",
		"pipe":                      "invalid IP",
	} {
		r, _ := http.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if got := clientAddr(r).String(); got != want {
			t.Errorf("clientAddr(%q) = %q, want %q", remote, got, want)
		}
	}
}
