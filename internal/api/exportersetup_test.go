package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/setuphelp"
)

// setupExporterHelp returns a signed-in viewer for a handler with the
// exporter setup API, on a host with the given interface addresses and a
// collector listening on listeners, with sflowPorts meant for sFlow.
func setupExporterHelp(t *testing.T, addrs []setuphelp.ServerAddress, listeners []netip.AddrPort, sflowPorts ...uint16) *client {
	t.Helper()
	return setupExporterHelpWithProblems(t, addrs, listeners, nil, sflowPorts...)
}

// setupExporterHelpWithProblems is setupExporterHelp with flow ports that
// could not be opened, for the reasons in problems.
func setupExporterHelpWithProblems(t *testing.T, addrs []setuphelp.ServerAddress, listeners []netip.AddrPort,
	problems []string, sflowPorts ...uint16,
) *client {
	t.Helper()
	orig := setuphelp.InterfaceAddrs
	setuphelp.InterfaceAddrs = func() ([]setuphelp.ServerAddress, error) { return addrs, nil }
	t.Cleanup(func() { setuphelp.InterfaceAddrs = orig })

	h, _ := newTestHandlerWithAuth(nil, WithExporterSetup(slog.New(slog.DiscardHandler),
		func() []netip.AddrPort { return listeners }, func() []uint16 { return sflowPorts },
		func() []string { return problems }))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return viewer
}

var (
	testServerAddrs = []setuphelp.ServerAddress{
		{Addr: netip.MustParseAddr("172.17.0.1"), Interface: "docker0"},
		{Addr: netip.MustParseAddr("192.0.2.10"), Interface: "eth0"},
		{Addr: netip.MustParseAddr("2001:db8::10"), Interface: "eth0"},
	}
	testListeners = []netip.AddrPort{
		netip.MustParseAddrPort("[::]:4739"),
		netip.MustParseAddrPort("[::]:2055"),
	}
)

func TestExporterSetupRequiresSignIn(t *testing.T) {
	viewer := setupExporterHelp(t, testServerAddrs, testListeners)
	anon := &client{t: t, h: viewer.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/exporter-setup", ""), http.StatusUnauthorized)
	expectStatus(t, anon.do(http.MethodGet, "/api/exporter-setup/mikrotik", ""), http.StatusUnauthorized)
}

func TestExporterSetupListsAddressesAndPorts(t *testing.T) {
	viewer := setupExporterHelp(t, testServerAddrs, testListeners)
	rec := viewer.do(http.MethodGet, "/api/exporter-setup", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[exporterSetupResponse](t, rec)
	want := []serverAddressJSON{
		{Address: "192.0.2.10", Interface: "eth0"},
		{Address: "2001:db8::10", Interface: "eth0"},
		{Address: "172.17.0.1", Interface: "docker0"},
	}
	if !slices.Equal(got.Addresses, want) {
		t.Errorf("addresses %+v, want %+v", got.Addresses, want)
	}
	if !slices.Equal(got.Ports, []uint16{2055, 4739}) || got.SuggestedPort != 2055 {
		t.Errorf("ports %v, suggested %d", got.Ports, got.SuggestedPort)
	}
	if got.ListenProblems == nil || len(got.ListenProblems) != 0 {
		t.Errorf("listen problems %#v, want an empty list", got.ListenProblems)
	}
}

func TestExporterSetupReportsPortsThatAreNotOpen(t *testing.T) {
	// 6343 is configured for sFlow, but another program holds it.
	problem := "UDP port 6343 is already in use by another program."
	viewer := setupExporterHelpWithProblems(t, testServerAddrs, testListeners, []string{problem}, 6343)
	rec := viewer.do(http.MethodGet, "/api/exporter-setup", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[exporterSetupResponse](t, rec)
	if !slices.Equal(got.Ports, []uint16{2055, 4739}) || len(got.SFlowPorts) != 0 {
		t.Errorf("ports %v, sFlow ports %v, want only the open ports", got.Ports, got.SFlowPorts)
	}
	if !slices.Equal(got.ListenProblems, []string{problem}) {
		t.Errorf("listen problems %v, want [%q]", got.ListenProblems, problem)
	}
}

func TestExporterSetupSFlowPorts(t *testing.T) {
	// 6400 is configured for sFlow but not open.
	viewer := setupExporterHelp(t, testServerAddrs, []netip.AddrPort{
		netip.MustParseAddrPort("[::]:6343"),
		netip.MustParseAddrPort("[::]:9995"),
	}, 6343, 6400)
	rec := viewer.do(http.MethodGet, "/api/exporter-setup", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[exporterSetupResponse](t, rec)
	// The suggested NetFlow port isn't the sFlow one, even though it is lower.
	if !slices.Equal(got.Ports, []uint16{6343, 9995}) || !slices.Equal(got.SFlowPorts, []uint16{6343}) || got.SuggestedPort != 9995 {
		t.Errorf("ports %v, sFlow ports %v, suggested %d", got.Ports, got.SFlowPorts, got.SuggestedPort)
	}
	rec = viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=192.0.2.10", "")
	expectStatus(t, rec, http.StatusOK)
	if m := decode[mikroTikSetupResponse](t, rec); m.Port != 9995 {
		t.Errorf("MikroTik port %d, want 9995", m.Port)
	}

	// With only an sFlow port open, it is still suggested: every port
	// accepts every protocol.
	viewer = setupExporterHelp(t, testServerAddrs, []netip.AddrPort{netip.MustParseAddrPort("[::]:6343")}, 6343)
	got = decode[exporterSetupResponse](t, viewer.do(http.MethodGet, "/api/exporter-setup", ""))
	if got.SuggestedPort != 6343 {
		t.Errorf("suggested %d, want 6343", got.SuggestedPort)
	}

	// The list is never null.
	viewer = setupExporterHelp(t, testServerAddrs, testListeners)
	if body := viewer.do(http.MethodGet, "/api/exporter-setup", "").Body.String(); !strings.Contains(body, `"sflow_ports":[]`) {
		t.Errorf("body %s, want an empty sflow_ports list", body)
	}
}

func TestRequestLocalAddr(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "[2001:db8::10]:8443"
	if got := requestLocalAddr(req); got != netip.MustParseAddr("2001:db8::10") {
		t.Errorf("from Host: %v", got)
	}
	req.Host = "eddymeter.example"
	if got := requestLocalAddr(req); got.IsValid() {
		t.Errorf("from a host name: %v, want none", got)
	}
	local := &net.TCPAddr{IP: net.ParseIP("::ffff:192.0.2.10"), Port: 8443}
	withLocal := req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, local))
	if got := requestLocalAddr(withLocal); got != netip.MustParseAddr("192.0.2.10") {
		t.Errorf("from the connection: %v", got)
	}
	// Behind a reverse proxy on the same host, the Host header wins.
	proxied := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8443}
	req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, proxied))
	req.Host = "198.51.100.20"
	if got := requestLocalAddr(req); got != netip.MustParseAddr("198.51.100.20") {
		t.Errorf("behind a proxy: %v", got)
	}
}

func TestExporterSetupWithACollectorBoundToOneAddress(t *testing.T) {
	viewer := setupExporterHelp(t, testServerAddrs, []netip.AddrPort{
		netip.MustParseAddrPort("172.17.0.1:2055"),
		netip.MustParseAddrPort("127.0.0.1:4739"),
	})
	rec := viewer.do(http.MethodGet, "/api/exporter-setup", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[exporterSetupResponse](t, rec)
	if want := []serverAddressJSON{{Address: "172.17.0.1", Interface: "docker0"}}; !slices.Equal(got.Addresses, want) {
		t.Errorf("addresses %+v, want only the one the collector is bound to", got.Addresses)
	}

	rec = viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik", "")
	expectStatus(t, rec, http.StatusOK)
	if m := decode[mikroTikSetupResponse](t, rec); m.Address != "172.17.0.1" || m.Port != 2055 || !m.Listening {
		t.Errorf("defaults %+v", m)
	}
	rec = viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=192.0.2.10&port=2055", "")
	expectStatus(t, rec, http.StatusOK)
	if m := decode[mikroTikSetupResponse](t, rec); m.Listening {
		t.Errorf("listening on an address the collector isn't bound to: %+v", m)
	}
}

func TestMikroTikSetup(t *testing.T) {
	viewer := setupExporterHelp(t, testServerAddrs, testListeners)

	rec := viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[mikroTikSetupResponse](t, rec)
	if got.Address != "192.0.2.10" || got.Port != 2055 || !got.Listening ||
		got.ActiveFlowTimeout != "1m" || got.InactiveFlowTimeout != "15s" {
		t.Errorf("defaults %+v", got)
	}
	want, err := setuphelp.MikroTikScript(setuphelp.MikroTikOptions{
		Addr: netip.MustParseAddr("192.0.2.10"), Port: 2055, ListenPorts: []uint16{2055, 4739},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Setup != want.Setup || got.Undo != want.Undo || got.Verify != want.Verify {
		t.Errorf("script %+v, want %+v", got, want)
	}

	rec = viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=198.51.100.20&port=9995", "")
	expectStatus(t, rec, http.StatusOK)
	got = decode[mikroTikSetupResponse](t, rec)
	if got.Address != "198.51.100.20" || got.Port != 9995 || got.Listening {
		t.Errorf("custom address and port %+v", got)
	}
	if !strings.Contains(got.Setup, "dst-address=198.51.100.20 port=9995 version=ipfix") {
		t.Errorf("setup %q", got.Setup)
	}

	for _, q := range []string{
		"address=127.0.0.1", "address=router.example", "address=fe80::1",
		"port=0", "port=65536", "port=abc",
	} {
		rec := viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?"+q, "")
		expectStatus(t, rec, http.StatusBadRequest)
		if e := decode[errorResponse](t, rec); e.Error == "" {
			t.Errorf("%s: no error message", q)
		}
	}
}

func TestMikroTikSetupWithoutDefaults(t *testing.T) {
	viewer := setupExporterHelp(t, nil, nil)
	expectStatus(t, viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?port=2055", ""), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=192.0.2.10", ""), http.StatusBadRequest)
	rec := viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=192.0.2.10&port=2055", "")
	expectStatus(t, rec, http.StatusOK)
	if got := decode[mikroTikSetupResponse](t, rec); got.Listening {
		t.Errorf("listening on a port the collector doesn't use: %+v", got)
	}
}

func TestScriptSetup(t *testing.T) {
	viewer := setupExporterHelp(t, testServerAddrs, testListeners)

	// The generic route returns the same commands as the MikroTik one.
	rec := viewer.do(http.MethodGet, "/api/exporter-setup/scripts/mikrotik?address=198.51.100.20&port=4739", "")
	expectStatus(t, rec, http.StatusOK)
	got := decode[scriptSetupResponse](t, rec)
	legacy := decode[mikroTikSetupResponse](t,
		viewer.do(http.MethodGet, "/api/exporter-setup/mikrotik?address=198.51.100.20&port=4739", ""))
	if got != legacy.scriptSetupResponse || got.Guide != "mikrotik" || !got.Listening {
		t.Errorf("scripts/mikrotik = %+v, mikrotik = %+v", got, legacy)
	}

	rec = viewer.do(http.MethodGet, "/api/exporter-setup/scripts/no-such-device", "")
	expectStatus(t, rec, http.StatusNotFound)
	if e := decode[errorResponse](t, rec); e.Error == "" {
		t.Error("no error message for an unknown guide")
	}
	expectStatus(t, viewer.do(http.MethodGet, "/api/exporter-setup/scripts/mikrotik?address=127.0.0.1", ""),
		http.StatusBadRequest)
}
