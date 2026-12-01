package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/collector"
	flowdecode "github.com/jlbyh2o/Eddymeter/internal/decode"
	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/devices/devicestest"
	"github.com/jlbyh2o/Eddymeter/internal/ingest"
)

type fakeCollector struct{ snap collector.Snapshot }

func (f fakeCollector) Snapshot() collector.Snapshot { return f.snap }

var testExporter = netip.MustParseAddr("192.0.2.77")

// setupDevices returns signed-in admin and viewer clients for a handler
// with the device API, and the device service with one pending device.
func setupDevices(t *testing.T, extra ...Option) (admin, viewer *client, svc *devices.Service, id uint32) {
	t.Helper()
	ctx := context.Background()
	svc = devices.New(devices.Options{Store: devicestest.NewStore()})
	if err := svc.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	now := time.Now().UTC()
	svc.SetStatsSource(fakeCollector{snap: collector.Snapshot{Exporters: []collector.ExporterStats{{
		Addr: testExporter, Version: flowdecode.IPFIX, FirstSeen: now, LastSeen: now,
		Packets: 12, Records: 340, PacketRate: 1.5, DecodeErrors: 2,
	}}}})
	svc.ExporterDiscovered(testExporter)
	if err := svc.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	views, err := svc.List(ctx)
	if err != nil || len(views) != 1 {
		t.Fatalf("List: %v, %v", views, err)
	}

	h, _ := newTestHandlerWithAuth(nil, append(extra, WithDevices(slog.New(slog.DiscardHandler), svc, nil))...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer, svc, views[0].ID
}

func TestDevicesRequireSignIn(t *testing.T) {
	admin, _, _, _ := setupDevices(t)
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/devices", ""), http.StatusUnauthorized)
}

func TestViewersCanListButNotChangeDevices(t *testing.T) {
	_, viewer, _, id := setupDevices(t)
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)

	rec := viewer.do(http.MethodGet, "/api/devices", "")
	expectStatus(t, rec, http.StatusOK)
	list := decode[devicesResponse](t, rec)
	if len(list.Devices) != 1 {
		t.Fatalf("devices %+v, want one", list.Devices)
	}
	d := list.Devices[0]
	if d.Address != testExporter.String() || d.Status != devices.StatusPending || d.Protocol != "IPFIX" {
		t.Errorf("device %+v, want the pending IPFIX exporter", d)
	}
	if d.Live == nil || d.Live.Packets != 12 || d.Live.Flows != 340 || d.Live.DecodeErrors != 2 || d.PacketRate != 1.5 {
		t.Errorf("device %+v live %+v, want the collector's counters", d, d.Live)
	}
	expectStatus(t, viewer.do(http.MethodGet, path, ""), http.StatusOK)

	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, path + "/approve", `{"name":"x"}`},
		{http.MethodPatch, path, `{"name":"x"}`},
		{http.MethodPost, path + "/ignore", ""},
		{http.MethodPost, path + "/unignore", ""},
		{http.MethodPut, path + "/vendor", `{"vendor_hint":"MikroTik"}`},
		{http.MethodPut, path + "/direction", `{"direction_from":"addresses"}`},
		{http.MethodDelete, path, ""},
	} {
		if rec := viewer.do(req.method, req.path, req.body); rec.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s: status %d, want 403", req.method, req.path, rec.Code)
		}
	}
}

func TestAdminManagesDevices(t *testing.T) {
	admin, _, svc, id := setupDevices(t)
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)

	expectStatus(t, admin.do(http.MethodPost, path+"/approve", `{"name":"  "}`), http.StatusBadRequest)
	rec := admin.do(http.MethodPost, path+"/approve", `{"name":"Edge router"}`)
	expectStatus(t, rec, http.StatusOK)
	if d := decode[deviceJSON](t, rec); d.Status != devices.StatusApproved || d.Name != "Edge router" {
		t.Errorf("approved %+v", d)
	}
	// The gate sees the approval right away.
	if gotID, status := svc.LookupExporter(testExporter); status != ingest.ExporterApproved || gotID != id {
		t.Errorf("gate lookup %d, %v; want %d, approved", gotID, status, id)
	}

	rec = admin.do(http.MethodPatch, path, `{"name":"Core"}`)
	expectStatus(t, rec, http.StatusOK)
	if d := decode[deviceJSON](t, rec); d.Name != "Core" {
		t.Errorf("renamed %+v", d)
	}

	rec = admin.do(http.MethodPut, path+"/vendor", `{"vendor_hint":"mikrotik"}`)
	expectStatus(t, rec, http.StatusOK)
	if d := decode[deviceJSON](t, rec); d.VendorHint != devices.VendorMikroTik || d.Name != "Core" {
		t.Errorf("after setting the vendor %+v", d)
	}
	expectStatus(t, admin.do(http.MethodPut, path+"/vendor", `{"vendor_hint":"bad\u0000"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/devices/999/vendor", `{"vendor_hint":""}`), http.StatusNotFound)

	if d := decode[deviceJSON](t, admin.do(http.MethodGet, path, "")); d.DirectionFrom != devices.DirectionFromInterfaces {
		t.Errorf("new device %+v, want direction from interfaces", d)
	}
	rec = admin.do(http.MethodPut, path+"/direction", `{"direction_from":"addresses"}`)
	expectStatus(t, rec, http.StatusOK)
	if d := decode[deviceJSON](t, rec); d.DirectionFrom != devices.DirectionFromAddresses || d.VendorHint != devices.VendorMikroTik {
		t.Errorf("after setting the direction %+v", d)
	}
	expectStatus(t, admin.do(http.MethodPut, path+"/direction", `{"direction_from":"ports"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, path+"/direction", `{}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/devices/999/direction", `{"direction_from":"interfaces"}`), http.StatusNotFound)

	expectStatus(t, admin.do(http.MethodPost, path+"/unignore", ""), http.StatusConflict)
	expectStatus(t, admin.do(http.MethodPost, path+"/ignore", ""), http.StatusOK)
	if _, status := svc.LookupExporter(testExporter); status != ingest.ExporterIgnored {
		t.Errorf("gate status %v after ignore, want ignored", status)
	}
	rec = admin.do(http.MethodPost, path+"/unignore", "")
	expectStatus(t, rec, http.StatusOK)
	if d := decode[deviceJSON](t, rec); d.Status != devices.StatusPending {
		t.Errorf("unignored %+v, want pending", d)
	}

	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNoContent)
	expectStatus(t, admin.do(http.MethodGet, path, ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodGet, "/api/devices/abc", ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodGet, "/api/devices/4294967296", ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodPut, path, `{}`), http.StatusMethodNotAllowed)
}

func TestDeviceNamesMustBeUnique(t *testing.T) {
	admin, _, svc, id := setupDevices(t)
	svc.ExporterDiscovered(netip.MustParseAddr("192.0.2.78"))
	if err := svc.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	expectStatus(t, admin.do(http.MethodPost, "/api/devices/"+strconv.FormatUint(uint64(id), 10)+"/approve",
		`{"name":"Edge"}`), http.StatusOK)
	list := decode[devicesResponse](t, admin.do(http.MethodGet, "/api/devices", ""))
	if len(list.Devices) != 2 {
		t.Fatalf("devices %+v, want two", list.Devices)
	}
	other := list.Devices[1]
	expectStatus(t, admin.do(http.MethodPost, "/api/devices/"+strconv.FormatUint(uint64(other.ID), 10)+"/approve",
		`{"name":"edge"}`), http.StatusConflict)
}
