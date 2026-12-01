package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/health"
)

// fakeHealth reports fixed health for device 1.
type fakeHealth struct {
	svc *devices.Service
}

func (f fakeHealth) Summaries(context.Context) (map[uint32]health.Summary, error) {
	return map[uint32]health.Summary{1: {Status: health.StatusWarning, Reasons: []string{"No interface is marked WAN."}}}, nil
}

func (f fakeHealth) Report(ctx context.Context, id uint32) (health.Report, error) {
	v, err := f.svc.Get(ctx, id)
	if err != nil {
		return health.Report{}, err
	}
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	return health.Report{
		Summary:       health.Summary{Status: health.StatusWarning, Reasons: []string{"No interface is marked WAN."}},
		Device:        v,
		FlowRate:      []health.RatePoint{{Time: at, FlowsPerSecond: 2.5}},
		SamplingRates: []health.SamplingRate{{Rate: 100, Records: 7, FirstSeen: at, LastSeen: at}},
		Hints: []health.Hint{
			{Kind: health.HintNoWAN, Severity: health.SeverityWarning, Title: "No interface is marked WAN.", Detail: "d"},
			{Kind: health.HintUnassignedInterfaces, Severity: health.SeverityNote, Title: "t", Interfaces: []uint32{3}},
		},
		CheckedAt: at,
		Since:     at.Add(-time.Hour),
	}, nil
}

func setupDeviceHealth(t *testing.T, h func(*devices.Service) DeviceHealth) (*client, uint32) {
	t.Helper()
	_, _, svc, id := setupDevices(t)
	handler, _ := newTestHandlerWithAuth(nil, WithDevices(slog.New(slog.DiscardHandler), svc, h(svc)))
	admin := &client{t: t, h: handler}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	return admin, id
}

func TestDeviceHealthReport(t *testing.T) {
	c, id := setupDeviceHealth(t, func(svc *devices.Service) DeviceHealth { return fakeHealth{svc: svc} })
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)

	rec := c.do(http.MethodGet, path+"/health", "")
	expectStatus(t, rec, http.StatusOK)
	rep := decode[deviceHealthJSON](t, rec)
	if rep.Status != health.StatusWarning || len(rep.Reasons) != 1 || rep.Device.ID != id {
		t.Errorf("report %+v", rep)
	}
	if len(rep.FlowRate) != 1 || rep.FlowRate[0].FlowsPerSecond != 2.5 || len(rep.SamplingRates) != 1 ||
		rep.SamplingRates[0].Rate != 100 || rep.CheckedAt == nil || rep.Since == nil || rep.ChecksFailed {
		t.Errorf("report %+v", rep)
	}
	if len(rep.Hints) != 2 || rep.Hints[0].Kind != health.HintNoWAN || rep.Hints[0].Interfaces == nil ||
		rep.Hints[1].Severity != health.SeverityNote || len(rep.Hints[1].Interfaces) != 1 {
		t.Errorf("hints %+v", rep.Hints)
	}

	expectStatus(t, c.do(http.MethodGet, "/api/devices/999/health", ""), http.StatusNotFound)
	expectStatus(t, c.do(http.MethodGet, "/api/devices/x/health", ""), http.StatusNotFound)
	anon := &client{t: t, h: c.h}
	expectStatus(t, anon.do(http.MethodGet, path+"/health", ""), http.StatusUnauthorized)

	// The list carries each device's summary.
	rec = c.do(http.MethodGet, "/api/devices", "")
	expectStatus(t, rec, http.StatusOK)
	list := decode[devicesResponse](t, rec)
	if len(list.Devices) != 1 || list.Devices[0].Health == nil || list.Devices[0].Health.Status != health.StatusWarning {
		t.Errorf("devices %+v, want a health summary", list.Devices)
	}
}

func TestDeviceHealthWithoutClickHouse(t *testing.T) {
	c, id := setupDeviceHealth(t, func(svc *devices.Service) DeviceHealth {
		return health.New(health.Options{Devices: svc})
	})
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)

	// A pending device has no summary in the list, and a report without
	// checks.
	list := decode[devicesResponse](t, c.do(http.MethodGet, "/api/devices", ""))
	if len(list.Devices) != 1 || list.Devices[0].Health != nil {
		t.Errorf("devices %+v, want no health summary for a pending device", list.Devices)
	}
	rec := c.do(http.MethodGet, path+"/health", "")
	expectStatus(t, rec, http.StatusOK)
	rep := decode[deviceHealthJSON](t, rec)
	if rep.Status != health.StatusOK || rep.FlowRate != nil || rep.CheckedAt != nil || rep.Hints == nil ||
		rep.Reasons == nil || rep.Device.Live == nil || rep.Device.Live.DecodeErrors != 2 {
		t.Errorf("report %+v", rep)
	}

	// Without a store, nothing can be dismissed.
	expectStatus(t, c.do(http.MethodPost, path+"/dismissed-prefixes", `{"prefix":"2001:db8::/64"}`), http.StatusNotImplemented)

	expectStatus(t, c.do(http.MethodPost, path+"/approve", `{"name":"Edge"}`), http.StatusOK)
	list = decode[devicesResponse](t, c.do(http.MethodGet, "/api/devices", ""))
	if len(list.Devices) != 1 || list.Devices[0].Health == nil || list.Devices[0].Health.Status != health.StatusOK {
		t.Errorf("devices %+v, want an OK summary", list.Devices)
	}
}

// suggestingHealth adds a public LAN prefix hint to every report.
type suggestingHealth struct {
	*health.Service
}

func (s suggestingHealth) Report(ctx context.Context, id uint32) (health.Report, error) {
	r, err := s.Service.Report(ctx, id)
	r.Hints = append(r.Hints, health.Hint{
		Kind: health.HintPublicLANPrefixes, Severity: health.SeverityWarning, Title: "t", Detail: "d",
		Prefixes: []health.PrefixSuggestion{{
			Prefix: netip.MustParsePrefix("2001:db8:1:2::/64"), Bytes: 500, Share: 0.25, LabelName: "LAN IPv6 2001:db8:1:2::/64",
		}},
	})
	return r, err
}

func TestDismissPrefix(t *testing.T) {
	c, id := setupDeviceHealth(t, func(svc *devices.Service) DeviceHealth {
		return suggestingHealth{health.New(health.Options{Devices: svc, Dismissals: &health.MemoryDismissals{}})}
	})
	path := "/api/devices/" + strconv.FormatUint(uint64(id), 10)
	expectStatus(t, c.do(http.MethodPost, path+"/approve", `{"name":"Home"}`), http.StatusOK)
	expectStatus(t, c.do(http.MethodPut, path+"/direction", `{"direction_from":"addresses"}`), http.StatusOK)

	rep := decode[deviceHealthJSON](t, c.do(http.MethodGet, path+"/health", ""))
	if len(rep.Hints) != 1 || len(rep.Hints[0].Prefixes) != 1 || rep.DismissedPrefixes == nil || len(rep.DismissedPrefixes) != 0 {
		t.Fatalf("report %+v", rep)
	}
	if p := rep.Hints[0].Prefixes[0]; p.Prefix != "2001:db8:1:2::/64" || p.Share != 0.25 || p.Bytes != 500 ||
		p.LabelName != "LAN IPv6 2001:db8:1:2::/64" {
		t.Errorf("suggestion %+v", p)
	}

	// Host bits are dropped.
	expectStatus(t, c.do(http.MethodPost, path+"/dismissed-prefixes", `{"prefix":"2001:db8:1:2::9/64"}`), http.StatusNoContent)
	rep = decode[deviceHealthJSON](t, c.do(http.MethodGet, path+"/health", ""))
	if len(rep.DismissedPrefixes) != 1 || rep.DismissedPrefixes[0] != "2001:db8:1:2::/64" {
		t.Errorf("dismissed %v", rep.DismissedPrefixes)
	}
	expectStatus(t, c.do(http.MethodPost, path+"/dismissed-prefixes", `{"prefix":"nope"}`), http.StatusBadRequest)
	expectStatus(t, c.do(http.MethodPost, "/api/devices/999/dismissed-prefixes", `{"prefix":"2001:db8::/64"}`), http.StatusNotFound)

	// Viewers can't dismiss.
	expectStatus(t, c.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: c.h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	expectStatus(t, viewer.do(http.MethodPost, path+"/dismissed-prefixes", `{"prefix":"2001:db8::/64"}`), http.StatusForbidden)
	expectStatus(t, viewer.do(http.MethodDelete, path+"/dismissed-prefixes/2001:db8:1:2::/64", ""), http.StatusForbidden)

	expectStatus(t, c.do(http.MethodDelete, path+"/dismissed-prefixes/2001:db8:1:2::/64", ""), http.StatusNoContent)
	rep = decode[deviceHealthJSON](t, c.do(http.MethodGet, path+"/health", ""))
	if len(rep.DismissedPrefixes) != 0 {
		t.Errorf("after restoring: dismissed %v", rep.DismissedPrefixes)
	}
	expectStatus(t, c.do(http.MethodDelete, path+"/dismissed-prefixes/x", ""), http.StatusBadRequest)

	// The web UI escapes the prefix in the path.
	expectStatus(t, c.do(http.MethodPost, path+"/dismissed-prefixes", `{"prefix":"2001:db8:1:2::/64"}`), http.StatusNoContent)
	expectStatus(t, c.do(http.MethodDelete, path+"/dismissed-prefixes/"+url.QueryEscape("2001:db8:1:2::/64"), ""), http.StatusNoContent)
	if rep = decode[deviceHealthJSON](t, c.do(http.MethodGet, path+"/health", "")); len(rep.DismissedPrefixes) != 0 {
		t.Errorf("after restoring with an escaped path: dismissed %v", rep.DismissedPrefixes)
	}
}
