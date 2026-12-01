package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/devices/devicestest"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces/interfacestest"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/snmp/snmptest"
)

// fakeSNMPPoll records the targets it is asked to poll.
type fakeSNMPPoll struct {
	mu      sync.Mutex
	targets []snmp.Target
	err     error
}

func (f *fakeSNMPPoll) poll(_ context.Context, t snmp.Target, _ snmp.PollOptions) (snmp.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets = append(f.targets, t)
	if f.err != nil {
		return snmp.Result{}, f.err
	}
	return snmp.Result{
		System:     snmp.System{ObjectID: "1.3.6.1.4.1.14988.1", Descr: "RouterOS RB5009UG+S+"},
		Interfaces: []snmp.Interface{{IfIndex: 1, Name: "ether1", Description: "ISP", Speed: 1_000_000_000}},
	}, nil
}

func (f *fakeSNMPPoll) last() snmp.Target {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.targets[len(f.targets)-1]
}

// setupSNMP returns signed-in admin and viewer clients for a handler with
// the SNMP API, and the path of a pending device.
func setupSNMP(t *testing.T, extra ...Option) (admin, viewer *client, poll *fakeSNMPPoll, path string) {
	t.Helper()
	ctx := context.Background()
	devs := devices.New(devices.Options{Store: devicestest.NewStore()})
	if err := devs.Load(ctx); err != nil {
		t.Fatal(err)
	}
	devs.ExporterDiscovered(testExporter)
	if err := devs.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	views, _ := devs.List(ctx)
	id := views[0].ID

	ifStore := interfacestest.NewStore()
	ifStore.AddDevice(id)
	ifaces := interfaces.New(interfaces.Options{Store: ifStore})
	if err := ifaces.Load(ctx); err != nil {
		t.Fatal(err)
	}
	store := snmptest.NewStore()
	store.AddDevice(id)
	box, err := secrets.LoadOrCreateBox(filepath.Join(t.TempDir(), secrets.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	poll = &fakeSNMPPoll{}
	svc := snmp.New(snmp.Options{
		Store: store, Box: box, Devices: devs, Interfaces: ifaces, Poll: poll.poll,
		Logger: slog.New(slog.DiscardHandler),
	})

	h, _ := newTestHandlerWithAuth(nil, append(extra, WithSNMP(slog.New(slog.DiscardHandler), svc))...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer, poll, "/api/devices/" + strconv.FormatUint(uint64(id), 10) + "/snmp"
}

const v3Request = `{"enabled":true,"version":"v3","security_level":"authPriv","username":"eddymeter",
	"auth_protocol":"SHA-256","auth_key":"auth-key-123","priv_protocol":"AES","priv_key":"priv-key-456"}`

func TestSNMPSettings(t *testing.T) {
	admin, viewer, _, path := setupSNMP(t)

	got := decode[snmpSettingsJSON](t, viewer.do(http.MethodGet, path, ""))
	if got.Configured || got.IntervalSeconds != 900 {
		t.Errorf("before saving: %+v", got)
	}

	rec := admin.do(http.MethodPut, path, v3Request)
	expectStatus(t, rec, http.StatusOK)
	for _, secret := range []string{"auth-key-123", "priv-key-456"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("the response contains the secret %q: %s", secret, rec.Body.String())
		}
	}
	got = decode[snmpSettingsJSON](t, rec)
	if !got.Configured || !got.Enabled || got.Version != snmp.V3 || got.Port != 161 || got.Target != "" ||
		!got.AuthKeySet || !got.PrivKeySet || got.CommunitySet || got.Username != "eddymeter" || got.NextPoll == nil {
		t.Errorf("saved: %+v", got)
	}

	// Viewers see the settings without secrets, and can't change them.
	rec = viewer.do(http.MethodGet, path, "")
	expectStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "auth-key-123") {
		t.Error("the settings contain a secret")
	}
	expectStatus(t, viewer.do(http.MethodPut, path, v3Request), http.StatusForbidden)
	expectStatus(t, viewer.do(http.MethodPost, path+"/test", v3Request), http.StatusForbidden)
	expectStatus(t, viewer.do(http.MethodDelete, path, ""), http.StatusForbidden)

	// Blank keys keep the stored ones.
	rec = admin.do(http.MethodPut, path, `{"enabled":false,"version":"v3","security_level":"authPriv",
		"username":"eddymeter","auth_protocol":"SHA-512","priv_protocol":"AES","port":1161}`)
	expectStatus(t, rec, http.StatusOK)
	got = decode[snmpSettingsJSON](t, rec)
	if got.Enabled || got.AuthProtocol != snmp.AuthSHA512 || !got.AuthKeySet || got.Port != 1161 || got.NextPoll != nil {
		t.Errorf("after changing: %+v", got)
	}
	// ...but only for the address and user they were saved with.
	rec = admin.do(http.MethodPut, path, `{"version":"v3","security_level":"authPriv",
		"username":"eddymeter","auth_protocol":"SHA-256","priv_protocol":"AES","target":"203.0.113.9"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), "enter the community or keys again") {
		t.Errorf("error = %s", rec.Body.String())
	}
	rec = admin.do(http.MethodPut, path, `{"version":"v3","security_level":"authPriv","username":"eddymeter",
		"auth_protocol":"SHA-256","auth_key":"auth-key-123","priv_protocol":"AES","priv_key":"priv-key-456",
		"target":"192.0.2.50"}`)
	expectStatus(t, rec, http.StatusOK)
	if got = decode[snmpSettingsJSON](t, rec); got.Target != "192.0.2.50" {
		t.Errorf("target = %q", got.Target)
	}

	rec = admin.do(http.MethodPut, path, `{"version":"v2c"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), "community") {
		t.Errorf("error = %s", rec.Body.String())
	}
	expectStatus(t, admin.do(http.MethodPut, path, `{"version":"v2c","community":"x","target":"nope"}`), http.StatusBadRequest)

	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNoContent)
	expectStatus(t, admin.do(http.MethodDelete, path, ""), http.StatusNotFound)
	if got := decode[snmpSettingsJSON](t, viewer.do(http.MethodGet, path, "")); got.Configured {
		t.Errorf("after deleting: %+v", got)
	}

	expectStatus(t, viewer.do(http.MethodGet, "/api/devices/999/snmp", ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodPut, "/api/devices/999/snmp", v3Request), http.StatusNotFound)
}

func TestSNMPDetectedVendor(t *testing.T) {
	tests := []struct {
		name   string
		system snmp.System
		want   string
	}{
		{"not read yet", snmp.System{}, `"detected":null`},
		{"with a guide", snmp.System{ObjectID: "1.3.6.1.4.1.14988.1", Descr: "RouterOS RB5009UG+S+"},
			`"detected":{"vendor":"MikroTik RouterOS","guide":"mikrotik",` +
				`"sys_object_id":"1.3.6.1.4.1.14988.1","sys_descr":"RouterOS RB5009UG+S+"}`},
		{"without a guide", snmp.System{ObjectID: "1.3.6.1.4.1.2636.1.1.1.2.164", Descr: "Juniper Networks, Inc. srx300"},
			`"detected":{"vendor":"Juniper Junos","guide":"",`},
		{"unknown vendor", snmp.System{ObjectID: "1.3.6.1.4.1.99999999.1", Descr: "Something"},
			`"detected":{"vendor":"","guide":"","sys_object_id":"1.3.6.1.4.1.99999999.1","sys_descr":"Something"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := snmp.View{Configured: true, Status: snmp.Status{System: tt.system}}
			b, err := json.Marshal(snmpResponse(v, time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), tt.want) {
				t.Errorf("response %s doesn't contain %s", b, tt.want)
			}
		})
	}
}

func TestSNMPTest(t *testing.T) {
	admin, _, poll, path := setupSNMP(t)
	rec := admin.do(http.MethodPost, path+"/test", `{"version":"v2c","community":"s3cret","port":1161}`)
	expectStatus(t, rec, http.StatusOK)
	got := decode[snmpTestResponse](t, rec)
	want := snmpInterfaceJSON{IfIndex: 1, Name: "ether1", Description: "ISP", Speed: 1_000_000_000}
	if len(got.Interfaces) != 1 || got.Interfaces[0] != want {
		t.Errorf("test = %+v", got)
	}
	if tgt := poll.last(); tgt.Addr != testExporter || tgt.Port != 1161 || tgt.Community != "s3cret" {
		t.Errorf("polled %+v", tgt)
	}
	// Nothing was saved.
	if got := decode[snmpSettingsJSON](t, admin.do(http.MethodGet, path, "")); got.Configured {
		t.Error("the test saved the settings")
	}

	poll.err = &snmp.PollError{Message: "no response from 192.0.2.77:161"}
	rec = admin.do(http.MethodPost, path+"/test", `{"version":"v2c","community":"s3cret"}`)
	expectStatus(t, rec, http.StatusUnprocessableEntity)
	if got := decode[errorResponse](t, rec); got.Error != "no response from 192.0.2.77:161" {
		t.Errorf("error = %+v", got)
	}
	expectStatus(t, admin.do(http.MethodPost, path+"/test", `{"version":"v3"}`), http.StatusBadRequest)
}

func TestScriptSNMP(t *testing.T) {
	admin, viewer, _, _ := setupSNMP(t)
	const route = "/api/exporter-setup/scripts/mikrotik/snmp"
	body := `{"address":"192.0.2.2","version":"v2c","community":"s3cret"}`
	expectStatus(t, viewer.do(http.MethodPost, route, body), http.StatusForbidden)

	rec := admin.do(http.MethodPost, route, body)
	expectStatus(t, rec, http.StatusOK)
	got := decode[snmpScriptResponse](t, rec)
	legacy := decode[snmpScriptResponse](t, admin.do(http.MethodPost, "/api/exporter-setup/mikrotik-snmp", body))
	if got != legacy || got.Setup == "" {
		t.Errorf("scripts/mikrotik/snmp = %+v, mikrotik-snmp = %+v", got, legacy)
	}
	expectStatus(t, admin.do(http.MethodPost, "/api/exporter-setup/scripts/no-such-device/snmp", body), http.StatusNotFound)

	// VyOS's SNMPv3 engine ID comes from the device ID.
	vyos := func(deviceID int) string {
		t.Helper()
		rec := admin.do(http.MethodPost, "/api/exporter-setup/scripts/vyos/snmp", fmt.Sprintf(
			`{"address":"192.0.2.2","device_id":%d,"version":"v3","security_level":"authPriv",`+
				`"auth_protocol":"SHA","auth_key":"auth-key-1","priv_protocol":"AES","priv_key":"priv-key-1"}`, deviceID))
		expectStatus(t, rec, http.StatusOK)
		return decode[snmpScriptResponse](t, rec).Setup
	}
	if a, b := vyos(7), vyos(8); a != vyos(7) || a == b {
		t.Errorf("VyOS commands for device 7 = %q, for device 8 = %q; want them the same on every call "+
			"and different for each device", a, b)
	}
}

func TestMikroTikSNMPHelper(t *testing.T) {
	admin, viewer, _, _ := setupSNMP(t)
	const route = "/api/exporter-setup/mikrotik-snmp"
	expectStatus(t, viewer.do(http.MethodPost, route, `{"address":"192.0.2.2","version":"v2c"}`), http.StatusForbidden)

	rec := admin.do(http.MethodPost, route, `{"address":"192.0.2.2","version":"v2c","community":"s3cret"}`)
	expectStatus(t, rec, http.StatusOK)
	got := decode[snmpScriptResponse](t, rec)
	if got.Address != "192.0.2.2" || got.Placeholders ||
		!strings.Contains(got.Setup, `name="s3cret" addresses=192.0.2.2/32 security=none read-access=yes write-access=no`) ||
		got.Restrict == "" || got.Undo == "" || got.Verify == "" {
		t.Errorf("helper = %+v", got)
	}

	rec = admin.do(http.MethodPost, route, `{"address":"192.0.2.2","version":"v3","security_level":"authPriv",
		"auth_protocol":"SHA-256","priv_protocol":"AES"}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[snmpScriptResponse](t, rec); !got.Placeholders || !strings.Contains(got.Setup, "security=private") {
		t.Errorf("v3 helper = %+v", got)
	}

	expectStatus(t, admin.do(http.MethodPost, route, `{"address":"127.0.0.1","version":"v2c"}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPost, route, `{"address":"192.0.2.2","version":"v3","security_level":"authPriv",
		"auth_protocol":"SHA-224"}`), http.StatusBadRequest)
}
