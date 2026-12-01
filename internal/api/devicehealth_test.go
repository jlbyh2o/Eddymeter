package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/health"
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

	expectStatus(t, c.do(http.MethodPost, path+"/approve", `{"name":"Edge"}`), http.StatusOK)
	list = decode[devicesResponse](t, c.do(http.MethodGet, "/api/devices", ""))
	if len(list.Devices) != 1 || list.Devices[0].Health == nil || list.Devices[0].Health.Status != health.StatusOK {
		t.Errorf("devices %+v, want an OK summary", list.Devices)
	}
}
