package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/devices/devicestest"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces/interfacestest"
)

// setupInterfaces returns signed-in admin and viewer clients for a handler
// with the interface API, and the path of a device whose flows crossed a
// WAN interface (ifIndex 1) and a LAN interface (ifIndex 2).
func setupInterfaces(t *testing.T) (admin, viewer *client, devicePath string) {
	t.Helper()
	ctx := context.Background()
	devs := devices.New(devices.Options{Store: devicestest.NewStore()})
	if err := devs.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	devs.ExporterDiscovered(testExporter)
	if err := devs.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	views, err := devs.List(ctx)
	if err != nil || len(views) != 1 {
		t.Fatalf("List: %v, %v", views, err)
	}
	id := views[0].ID

	store := interfacestest.NewStore()
	store.AddDevice(id)
	svc := interfaces.New(interfaces.Options{Store: store})
	if err := svc.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	lan, remote := netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("198.51.100.1")
	records := make([]flow.Record, 0, 2*interfaces.MinClassifiedFlows)
	for range interfaces.MinClassifiedFlows {
		records = append(records,
			flow.Record{TimeReceived: time.Now(), DeviceID: id, InIf: 2, OutIf: 1, SrcAddr: lan, DstAddr: remote, Bytes: 100},
			flow.Record{TimeReceived: time.Now(), DeviceID: id, InIf: 1, OutIf: 2, SrcAddr: remote, DstAddr: lan, Bytes: 300})
	}
	svc.Observe(records)
	if err := svc.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	h, _ := newTestHandlerWithAuth(nil, WithInterfaces(slog.New(slog.DiscardHandler), svc, devs))
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer, "/api/devices/" + strconv.FormatUint(uint64(id), 10)
}

func TestInterfacesRequireSignIn(t *testing.T) {
	admin, _, path := setupInterfaces(t)
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/interfaces", ""), http.StatusUnauthorized)
	expectStatus(t, anon.do(http.MethodGet, path+"/interfaces", ""), http.StatusUnauthorized)
}

func TestViewersCanListButNotChangeInterfaces(t *testing.T) {
	_, viewer, path := setupInterfaces(t)

	rec := viewer.do(http.MethodGet, path+"/interfaces", "")
	expectStatus(t, rec, http.StatusOK)
	list := decode[interfaceListResponse](t, rec).Interfaces
	if len(list) != 2 {
		t.Fatalf("interfaces %+v, want two", list)
	}
	wan, lan := list[0], list[1]
	if wan.IfIndex != 1 || wan.Role == nil || *wan.Role != interfaces.RoleWAN ||
		wan.RoleSource == nil || *wan.RoleSource != interfaces.SourceSuggested ||
		wan.Suggestion == nil || wan.Suggestion.Reason != "100% of IPv4 traffic on this interface is to or from public addresses" {
		t.Errorf("WAN %+v", wan)
	}
	if wan.PublicShare == nil || *wan.PublicShare != 1 || wan.TrafficShare != 0.5 || wan.Flows != 100 {
		t.Errorf("WAN stats %+v", wan)
	}
	if lan.IfIndex != 2 || lan.Role == nil || *lan.Role != interfaces.RoleLAN || lan.PublicShare == nil || *lan.PublicShare != 0 {
		t.Errorf("LAN %+v", lan)
	}

	all := decode[interfaceListResponse](t, viewer.do(http.MethodGet, "/api/interfaces", "")).Interfaces
	if len(all) != 2 {
		t.Errorf("all interfaces %+v, want two", all)
	}

	for _, req := range []struct{ method, path, body string }{
		{http.MethodPatch, path + "/interfaces/1", `{"name":"x"}`},
		{http.MethodPut, path + "/interfaces/1/role", `{"role":"wan"}`},
		{http.MethodDelete, path + "/interfaces/1/role", ""},
		{http.MethodPost, path + "/accept-role-suggestions", ""},
	} {
		if rec := viewer.do(req.method, req.path, req.body); rec.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s: status %d, want 403", req.method, req.path, rec.Code)
		}
	}
}

func TestAdminSetsInterfaceNamesAndRoles(t *testing.T) {
	admin, _, path := setupInterfaces(t)

	// Naming an interface updates its suggestion.
	rec := admin.do(http.MethodPatch, path+"/interfaces/2", `{"name":" Guest Wi-Fi "}`)
	expectStatus(t, rec, http.StatusOK)
	in := decode[interfaceJSON](t, rec)
	if in.Name != "Guest Wi-Fi" || in.DisplayName != "Guest Wi-Fi" || in.Suggestion == nil ||
		in.Suggestion.Reason != `the name "Guest Wi-Fi" contains "guest"` || in.TrafficShare != 0.5 {
		t.Errorf("renamed %+v", in)
	}
	expectStatus(t, admin.do(http.MethodPatch, path+"/interfaces/1", `{"name":"guest wi-fi"}`), http.StatusConflict)
	expectStatus(t, admin.do(http.MethodPatch, path+"/interfaces/1", `{"name":"router"}`), http.StatusBadRequest)

	// A manual role.
	expectStatus(t, admin.do(http.MethodPut, path+"/interfaces/2/role", `{"role":"transit"}`), http.StatusBadRequest)
	rec = admin.do(http.MethodPut, path+"/interfaces/2/role", `{"role":"ignore"}`)
	expectStatus(t, rec, http.StatusOK)
	in = decode[interfaceJSON](t, rec)
	if in.Role == nil || *in.Role != interfaces.RoleIgnore || *in.RoleSource != interfaces.SourceManual {
		t.Errorf("set role %+v", in)
	}

	// Clearing it brings back the suggestion.
	rec = admin.do(http.MethodDelete, path+"/interfaces/2/role", "")
	expectStatus(t, rec, http.StatusOK)
	in = decode[interfaceJSON](t, rec)
	if in.Role == nil || *in.Role != interfaces.RoleLAN || *in.RoleSource != interfaces.SourceSuggested {
		t.Errorf("cleared role %+v", in)
	}

	// Accept all suggestions.
	rec = admin.do(http.MethodPost, path+"/accept-role-suggestions", "")
	expectStatus(t, rec, http.StatusOK)
	accepted := decode[acceptSuggestionsResponse](t, rec)
	if accepted.Accepted != 2 || len(accepted.Interfaces) != 2 {
		t.Fatalf("accepted %+v", accepted)
	}
	for _, in := range accepted.Interfaces {
		if in.RoleSource == nil || *in.RoleSource != interfaces.SourceManual {
			t.Errorf("interface %d not confirmed: %+v", in.IfIndex, in)
		}
	}

	// Missing devices and interfaces.
	for _, p := range []string{
		path + "/interfaces/3", path + "/interfaces/0", path + "/interfaces/x", "/api/devices/999/interfaces/1",
	} {
		expectStatus(t, admin.do(http.MethodPatch, p, `{"name":"x"}`), http.StatusNotFound)
	}
	expectStatus(t, admin.do(http.MethodGet, "/api/devices/999/interfaces", ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodPost, "/api/devices/999/accept-role-suggestions", ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodPost, path+"/interfaces/1/role", `{}`), http.StatusMethodNotAllowed)
}
