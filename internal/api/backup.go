package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/backup"
)

// Backups writes and restores configuration backups. *backup.Service
// implements it.
type Backups interface {
	Create(ctx context.Context, passphrase string) ([]byte, backup.Summary, error)
	Check(ctx context.Context, raw []byte, passphrase string) (backup.Summary, error)
	Restore(ctx context.Context, raw []byte, passphrase string) (backup.Summary, error)
}

// maxRestoreBodyBytes bounds a restore request: the backup file, as a JSON
// string, may be up to twice its size once escaped.
const maxRestoreBodyBytes = 2*backup.MaxFileBytes + maxBodyBytes

// restoreReadTimeout is how long uploading a backup to restore may take.
const restoreReadTimeout = 5 * time.Minute

// WithBackup adds the configuration backup API.
//
//	POST /api/backup                 {"passphrase": "..."}
//	POST /api/setup/restore/check    {"backup": "<file contents>", "passphrase": "..."}
//	POST /api/setup/restore          {"backup": "<file contents>", "passphrase": "..."}
//
// /api/backup is for admins and returns the backup file as an attachment.
// The restore endpoints need no sign-in, like creating the first admin, and
// work only until the first account exists; afterward they return 409.
// Both check the backup and return its summary; /api/setup/restore then
// restores it, after which the user signs in with an account from it:
//
//	{"summary": {"version": 1, "flowalyzer_version": "1.2.0", "created_at": "...",
//	  "users": 2, "admins": 1, "devices": 3, "interfaces": 24, "snmp_devices": 1,
//	  "subnet_labels": 5, "saved_views": 4, "tls_certificate": true,
//	  "organization_name": "Example"}}
//
// A backup that can't be restored, or a wrong passphrase, gets 400 with a
// message for the user.
func WithBackup(logger *slog.Logger, backups Backups) Option {
	return func(rt *router) {
		rt.admin(http.MethodPost, "/api/backup", handleCreateBackup(logger, backups))
		rt.public(http.MethodPost, "/api/setup/restore/check", handleRestore(logger, rt, backups, false))
		rt.public(http.MethodPost, "/api/setup/restore", handleRestore(logger, rt, backups, true))
	}
}

type createBackupRequest struct {
	Passphrase string `json:"passphrase"`
}

func handleCreateBackup(logger *slog.Logger, backups Backups) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createBackupRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		raw, summary, err := backups.Create(r.Context(), req.Passphrase)
		if err != nil {
			writeBackupError(w, logger, err)
			return
		}
		recordAudit(r, "backup.download", noTarget, "Downloaded a configuration backup (%s)", backupCounts(summary))
		name := "flowalyzer-backup-" + summary.CreatedAt.Format("2006-01-02") + ".json"
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
		h.Set("Content-Length", strconv.Itoa(len(raw)))
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
}

type restoreRequest struct {
	// Backup is the file's contents as a string, so the bytes the
	// passphrase authenticates arrive unchanged.
	Backup     string `json:"backup"`
	Passphrase string `json:"passphrase"`
}

type restoreResponse struct {
	Summary backup.Summary `json:"summary"`
}

func handleRestore(logger *slog.Logger, rt *router, backups Backups, restore bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Refuse before reading a large body once setup is done.
		needed, err := rt.authn.SetupNeeded(r.Context())
		if err != nil {
			writeBackupError(w, logger, err)
			return
		}
		if !needed {
			writeBackupError(w, logger, backup.ErrSetupComplete)
			return
		}
		// A large backup may take longer to upload than the server's
		// read timeout allows other requests.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(restoreReadTimeout))
		var req restoreRequest
		if !decodeJSONLimit(w, r, &req, maxRestoreBodyBytes) {
			return
		}
		if !restore {
			summary, err := backups.Check(r.Context(), []byte(req.Backup), req.Passphrase)
			if err != nil {
				writeBackupError(w, logger, err)
				return
			}
			writeJSON(w, http.StatusOK, restoreResponse{Summary: summary})
			return
		}
		summary, err := backups.Restore(r.Context(), []byte(req.Backup), req.Passphrase)
		if err != nil {
			writeBackupError(w, logger, err)
			return
		}
		recordAuditAs(r, audit.Actor{}, "restore.complete", noTarget,
			"Restored the configuration from a backup made %s by Flowalyzer %s (%s)",
			summary.CreatedAt.Format("2006-01-02 15:04 MST"), summary.FlowalyzerVersion, backupCounts(summary))
		writeJSON(w, http.StatusOK, restoreResponse{Summary: summary})
	}
}

// backupCounts describes the size of a backup for the audit log, such as
// "1 user, 3 devices".
func backupCounts(s backup.Summary) string {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	return plural(s.Users, "user", "users") + ", " + plural(s.Devices, "device", "devices")
}

func writeBackupError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if v, ok := errors.AsType[*backup.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: v.Message})
		return
	}
	switch {
	case errors.Is(err, backup.ErrWrongPassphrase):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "The passphrase is wrong."})
	case errors.Is(err, backup.ErrTampered):
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: "The backup file was changed after it was written, or is damaged. Restore an unchanged copy.",
		})
	case errors.Is(err, backup.ErrSetupComplete):
		writeJSON(w, http.StatusConflict, errorResponse{
			Error: "A backup can be restored only before the first admin account is created.",
		})
	case errors.Is(err, backup.ErrBusy):
		writeJSON(w, http.StatusConflict, errorResponse{
			Error: "Another backup is being made, checked, or restored. Try again in a moment.",
		})
	default:
		logger.Error("backup request failed", slog.Any("error", err))
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
	}
}
