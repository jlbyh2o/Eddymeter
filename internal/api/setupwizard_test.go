package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/settings/settingstest"
	"github.com/jlbyh2o/Flowalyzer/internal/wizard"
)

func newWizardHandler(t *testing.T) (http.Handler, *wizard.Service) {
	t.Helper()
	svc := wizard.New(wizard.Options{Store: settingstest.NewStore()})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	checker := &wizard.SystemChecker{
		PostgresVersion:   func(context.Context) (string, error) { return "18.1", nil },
		ClickHouseVersion: func(context.Context) (string, error) { return "25.12.1.1", nil },
		MemInfoPath:       "/nonexistent/meminfo",
		DataDir:           "/data",
		StatFS: func(string) (wizard.DiskStats, error) {
			return wizard.DiskStats{TotalBytes: 100 << 30, FreeBytes: 60 << 30}, nil
		},
	}
	h, _ := newTestHandlerWithAuth(nil, WithSetupWizard(slog.New(slog.DiscardHandler), svc, checker))
	return h, svc
}

func TestSetupSystemCheckAccess(t *testing.T) {
	h, _ := newWizardHandler(t)
	anon := &client{t: t, h: h}

	// Before the first admin exists, anyone can run the system check.
	rec := anon.do(http.MethodGet, "/api/setup/system-check", "")
	expectStatus(t, rec, http.StatusOK)
	res := decode[wizard.SystemCheck](t, rec)
	if len(res.Databases) != 2 || res.Databases[0].Version != "18.1" || res.Disk.FreeBytes != 60<<30 ||
		res.Memory.Status != wizard.CheckUnknown {
		t.Errorf("system check = %+v", res)
	}

	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)

	// Afterward, only admins can.
	expectStatus(t, anon.do(http.MethodGet, "/api/setup/system-check", ""), http.StatusUnauthorized)
	expectStatus(t, viewer.do(http.MethodGet, "/api/setup/system-check", ""), http.StatusForbidden)
	expectStatus(t, admin.do(http.MethodGet, "/api/setup/system-check", ""), http.StatusOK)
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/system-check", ""), http.StatusMethodNotAllowed)
}

func TestSetupProgressAccess(t *testing.T) {
	h, _ := newWizardHandler(t)
	anon := &client{t: t, h: h}

	// Nobody can see or change progress before the first admin exists.
	expectStatus(t, anon.do(http.MethodGet, "/api/setup/progress", ""), http.StatusUnauthorized)
	expectStatus(t, anon.do(http.MethodPut, "/api/setup/progress", `{"step":"done"}`), http.StatusUnauthorized)
	expectStatus(t, anon.do(http.MethodPost, "/api/setup/complete", ""), http.StatusUnauthorized)

	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)

	expectStatus(t, viewer.do(http.MethodGet, "/api/setup/progress", ""), http.StatusForbidden)
	expectStatus(t, viewer.do(http.MethodPut, "/api/setup/progress", `{"step":"done"}`), http.StatusForbidden)
	expectStatus(t, viewer.do(http.MethodPost, "/api/setup/complete", ""), http.StatusForbidden)
	expectStatus(t, anon.do(http.MethodGet, "/api/setup/progress", ""), http.StatusUnauthorized)
	expectStatus(t, admin.do(http.MethodDelete, "/api/setup/progress", ""), http.StatusMethodNotAllowed)
}

func TestSetupProgressAndComplete(t *testing.T) {
	h, svc := newWizardHandler(t)
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)

	rec := admin.do(http.MethodGet, "/api/setup/progress", "")
	expectStatus(t, rec, http.StatusOK)
	st := decode[wizardStateJSON](t, rec)
	if st.Step != "" || st.Completed || st.CompletedAt != nil || st.Skipped == nil {
		t.Errorf("initial state = %+v", st)
	}

	rec = admin.do(http.MethodPut, "/api/setup/progress", `{"step":"interfaces","skipped":["device"]}`)
	expectStatus(t, rec, http.StatusOK)
	st = decode[wizardStateJSON](t, rec)
	if st.Step != wizard.StepInterfaces || !slices.Equal(st.Skipped, []wizard.Step{wizard.StepDevice}) {
		t.Errorf("state = %+v", st)
	}
	if got := decode[wizardStateJSON](t, admin.do(http.MethodGet, "/api/setup/progress", "")); got.Step != wizard.StepInterfaces {
		t.Errorf("state after reload = %+v", got)
	}

	expectStatus(t, admin.do(http.MethodPut, "/api/setup/progress", `{"step":"nowhere"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/setup/progress", `{"step":"done","skipped":["admin"]}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/setup/progress", `not json`), http.StatusBadRequest)

	rec = admin.do(http.MethodPost, "/api/setup/complete", "")
	expectStatus(t, rec, http.StatusOK)
	st = decode[wizardStateJSON](t, rec)
	if !st.Completed || st.CompletedAt == nil || st.Step != wizard.StepDone ||
		!slices.Equal(st.Skipped, []wizard.Step{wizard.StepDevice}) {
		t.Errorf("completed state = %+v", st)
	}
	if !svc.State().Completed() {
		t.Error("the service does not report setup as completed")
	}
}
