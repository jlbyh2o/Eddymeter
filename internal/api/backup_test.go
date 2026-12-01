package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/backup"
)

// fakeBackups records calls and returns canned results.
type fakeBackups struct {
	file       string
	passphrase string
	err        error
	restored   bool
}

var fakeSummary = backup.Summary{
	Version: 1, FlowalyzerVersion: "1.2.3", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	Users: 1, Admins: 1, Devices: 3,
}

func (f *fakeBackups) Create(_ context.Context, passphrase string) ([]byte, backup.Summary, error) {
	if err := backup.CheckPassphrase(passphrase); err != nil {
		return nil, backup.Summary{}, err
	}
	f.passphrase = passphrase
	return []byte(`{"format":"flowalyzer-config-backup"}`), fakeSummary, nil
}

func (f *fakeBackups) Check(_ context.Context, raw []byte, passphrase string) (backup.Summary, error) {
	f.file, f.passphrase = string(raw), passphrase
	return fakeSummary, f.err
}

func (f *fakeBackups) Restore(_ context.Context, raw []byte, passphrase string) (backup.Summary, error) {
	f.file, f.passphrase = string(raw), passphrase
	if f.err != nil {
		return backup.Summary{}, f.err
	}
	f.restored = true
	return fakeSummary, nil
}

func restoreBody(file, passphrase string) string {
	raw, _ := json.Marshal(restoreRequest{Backup: file, Passphrase: passphrase})
	return string(raw)
}

func TestBackupDownload(t *testing.T) {
	f := newAuditFixture()
	backups := &fakeBackups{}
	h, _ := newTestHandlerWithAuth(nil, f.option(), WithBackup(slog.New(slog.DiscardHandler), backups))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	anon := &client{t: t, h: h}

	body := `{"passphrase":"a long passphrase"}`
	expectStatus(t, anon.do(http.MethodPost, "/api/backup", body), http.StatusUnauthorized)
	expectStatus(t, viewer.do(http.MethodPost, "/api/backup", body), http.StatusForbidden)

	rec := admin.do(http.MethodPost, "/api/backup", `{"passphrase":"short"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), "at least 12 characters") {
		t.Errorf("short passphrase response = %s", rec.Body)
	}

	rec = admin.do(http.MethodPost, "/api/backup", body)
	expectStatus(t, rec, http.StatusOK)
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="flowalyzer-backup-2026-01-02.json"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), "flowalyzer-config-backup") {
		t.Errorf("response = %v %s", rec.Header(), rec.Body)
	}
	entry := f.one(t, "backup.download")
	if entry.ActorName != "admin" || !strings.Contains(entry.Summary, "(1 user, 3 devices)") {
		t.Errorf("audit entry = %+v", entry)
	}
	f.noSecrets(t, "a long passphrase")
}

func TestRestore(t *testing.T) {
	f := newAuditFixture()
	backups := &fakeBackups{}
	h, _ := newTestHandlerWithAuth(nil, f.option(), WithBackup(slog.New(slog.DiscardHandler), backups))
	anon := &client{t: t, h: h}

	// The file arrives exactly as it was read.
	file := "{\n  \"format\": \"flowalyzer-config-backup\", \"x\": \"a < b\"\n}\n"
	rec := anon.do(http.MethodPost, "/api/setup/restore/check", restoreBody(file, "the passphrase"))
	expectStatus(t, rec, http.StatusOK)
	res := decode[restoreResponse](t, rec)
	if res.Summary.Users != 1 || backups.file != file || backups.passphrase != "the passphrase" || backups.restored {
		t.Errorf("check = %+v, fake = %+v", res, backups)
	}

	backups.err = backup.ErrWrongPassphrase
	rec = anon.do(http.MethodPost, "/api/setup/restore", restoreBody(file, "wrong"))
	expectStatus(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), "passphrase is wrong") {
		t.Errorf("wrong passphrase response = %s", rec.Body)
	}
	backups.err = backup.ErrTampered
	expectStatus(t, anon.do(http.MethodPost, "/api/setup/restore/check", restoreBody(file, "x")), http.StatusBadRequest)
	backups.err = &backup.ValidationError{Message: "This backup was made by a newer version of Flowalyzer."}
	rec = anon.do(http.MethodPost, "/api/setup/restore/check", restoreBody(file, "x"))
	expectStatus(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), "newer version") {
		t.Errorf("newer version response = %s", rec.Body)
	}
	backups.err = backup.ErrBusy
	expectStatus(t, anon.do(http.MethodPost, "/api/setup/restore", restoreBody(file, "x")), http.StatusConflict)
	if len(f.find("restore.complete")) != 0 {
		t.Error("a failed restore was recorded as complete")
	}

	backups.err = nil
	rec = anon.do(http.MethodPost, "/api/setup/restore", restoreBody(file, "the passphrase"))
	expectStatus(t, rec, http.StatusOK)
	if !backups.restored {
		t.Error("the backup was not restored")
	}
	entry := f.one(t, "restore.complete")
	if entry.ActorID != 0 || entry.ClientAddr.String() != "192.0.2.10" || !strings.Contains(entry.Summary, "Flowalyzer 1.2.3") {
		t.Errorf("audit entry = %+v", entry)
	}

	// Requests must be JSON, like every state-changing request.
	expectStatus(t, anon.do(http.MethodPost, "/api/setup/restore", restoreBody(file, "x"), "Content-Type", "text/plain"),
		http.StatusUnsupportedMediaType)
}

func TestRestoreRefusedAfterSetup(t *testing.T) {
	backups := &fakeBackups{}
	h, _ := newTestHandlerWithAuth(nil, WithBackup(slog.New(slog.DiscardHandler), backups))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)

	for _, c := range []*client{{t: t, h: h}, admin} {
		for _, path := range []string{"/api/setup/restore", "/api/setup/restore/check"} {
			rec := c.do(http.MethodPost, path, restoreBody("{}", "the passphrase"))
			expectStatus(t, rec, http.StatusConflict)
			if !strings.Contains(rec.Body.String(), "only before the first admin") {
				t.Errorf("%s response = %s", path, rec.Body)
			}
		}
	}
	if backups.file != "" || backups.restored {
		t.Error("the backup service was called after setup")
	}
}

func TestRestoreBodyLimit(t *testing.T) {
	backups := &fakeBackups{}
	h, _ := newTestHandlerWithAuth(nil, WithBackup(slog.New(slog.DiscardHandler), backups))
	anon := &client{t: t, h: h}
	// Larger than any accepted file, even once escaped.
	big := strings.Repeat(`"`, maxRestoreBodyBytes/2+1)
	expectStatus(t, anon.do(http.MethodPost, "/api/setup/restore/check", restoreBody(big, "x")), http.StatusBadRequest)
	if backups.file != "" {
		t.Error("an oversized request reached the backup service")
	}
}
