package iana

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// servicesCSV mimics IANA's file: extra columns, unnamed and unassigned
// rows, a port range, aliases, and a quoted description with a line break.
const servicesCSV = "\ufeffService Name,Port Number,Transport Protocol,Description,Assignee\n" +
	",0,tcp,Reserved,\n" +
	"ssh,22,tcp,The Secure Shell (SSH) Protocol,\n" +
	"domain,53,tcp,Domain Name Server,\n" +
	"domain,53,udp,Domain Name Server,\n" +
	"http,80,tcp,World Wide Web HTTP,\n" +
	"www,80,tcp,World Wide Web HTTP,\n" +
	"https,443,tcp,\"http protocol over\nTLS/SSL\",\n" +
	"https,443,udp,http protocol over TLS/SSL,\n" +
	"https,443,sctp,HTTPS,\n" +
	"https,443,dccp,HTTPS,\n" +
	"bootps,67,udp,Bootstrap Protocol Server,\n" +
	"bootpc,68,udp,Bootstrap Protocol Client,\n" +
	"x11,6000-6063,tcp,X Window System,\n" +
	",1024-1100,udp,Unassigned,\n" +
	"bogus,70000,tcp,Out of range,\n" +
	"shortrow,99\n"

const protocolsCSV = "Decimal,Keyword,Protocol,IPv6 Extension Header,Reference\n" +
	"1,ICMP,Internet Control Message,,[RFC 792]\n" +
	"6,TCP,Transmission Control,,[RFC 9293]\n" +
	"13,ARGUS (deprecated),ARGUS,,\n" +
	"17,UDP,User Datagram,,[RFC 768]\n" +
	"58,IPv6-ICMP,ICMP for IPv6,,[RFC 8200]\n" +
	"61,,any host internal protocol,,\n" +
	"148-252,,Unassigned,,\n"

func testRegistry(t *testing.T) *Registry {
	t.Helper()
	services, err := ParseServices(strings.NewReader(servicesCSV))
	if err != nil {
		t.Fatalf("ParseServices: %v", err)
	}
	protocols, err := ParseProtocols(strings.NewReader(protocolsCSV))
	if err != nil {
		t.Fatalf("ParseProtocols: %v", err)
	}
	return New("2026-11-25", services, protocols)
}

func TestParseServices(t *testing.T) {
	entries, err := ParseServices(strings.NewReader(servicesCSV))
	if err != nil {
		t.Fatal(err)
	}
	// ssh, domain×2, http, www, https×3 (not dccp), bootps, bootpc, x11.
	if len(entries) != 11 {
		t.Fatalf("got %d entries, want 11: %+v", len(entries), entries)
	}
	x11 := entries[len(entries)-1]
	if x11 != (ServiceEntry{Name: "x11", Protocol: ProtocolTCP, FirstPort: 6000, LastPort: 6063}) {
		t.Errorf("x11 = %+v", x11)
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := ParseServices(strings.NewReader("Name,Port\nssh,22\n")); err == nil {
		t.Error("ParseServices accepted a file without the expected columns")
	}
	if _, err := ParseServices(strings.NewReader("Service Name,Port Number,Transport Protocol\n")); err == nil {
		t.Error("ParseServices accepted an empty registry")
	}
	if _, err := ParseProtocols(strings.NewReader("<html>not a csv</html>")); err == nil {
		t.Error("ParseProtocols accepted HTML")
	}
}

func TestServiceLookups(t *testing.T) {
	r := testRegistry(t)

	tests := []struct {
		proto uint8
		port  uint16
		name  string
		iana  string
	}{
		{ProtocolTCP, 443, "HTTPS", "https"},
		{ProtocolUDP, 443, "HTTPS", "https"},
		{ProtocolSCTP, 443, "HTTPS", "https"},
		{ProtocolTCP, 22, "SSH", "ssh"},
		{ProtocolUDP, 53, "DNS", "domain"},
		{ProtocolTCP, 80, "HTTP", "http"}, // the first name wins over the alias "www"
		{ProtocolUDP, 67, "DHCP", "bootps"},
		{ProtocolTCP, 6010, "X11", "x11"},
		{ProtocolUDP, 22, "", ""},
		{33, 443, "", ""}, // DCCP is not loaded
		{ProtocolTCP, 0, "", ""},
	}
	for _, tt := range tests {
		if got := r.ServiceName(tt.proto, tt.port); got != tt.name {
			t.Errorf("ServiceName(%d, %d) = %q, want %q", tt.proto, tt.port, got, tt.name)
		}
		s, ok := r.Service(tt.proto, tt.port)
		if ok != (tt.iana != "") || s.Name != tt.iana {
			t.Errorf("Service(%d, %d) = %+v, %v", tt.proto, tt.port, s, ok)
		}
	}

	if got := r.ServiceCount(); got != 1+2+1+3+2+64 {
		t.Errorf("ServiceCount = %d", got)
	}
	n := 0
	for s := range r.Services() {
		if s.Name == "" || s.DisplayName == "" {
			t.Errorf("Services yielded %+v", s)
		}
		n++
	}
	if n != r.ServiceCount() {
		t.Errorf("Services yielded %d, want %d", n, r.ServiceCount())
	}
}

func TestLookupService(t *testing.T) {
	r := testRegistry(t)
	tcp, udp, sctp := ProtocolTCP, ProtocolUDP, ProtocolSCTP

	tests := []struct {
		name string
		want []PortKey
	}{
		{"https", []PortKey{{tcp, 443}, {udp, 443}, {sctp, 443}}},
		{" HTTPS ", []PortKey{{tcp, 443}, {udp, 443}, {sctp, 443}}},
		{"dns", []PortKey{{tcp, 53}, {udp, 53}}},
		{"Domain", []PortKey{{tcp, 53}, {udp, 53}}},
		{"www", []PortKey{{tcp, 80}}},
		{"http", []PortKey{{tcp, 80}}},
		{"dhcp", []PortKey{{udp, 67}, {udp, 68}}},
		{"nope", nil},
	}
	for _, tt := range tests {
		if got := r.LookupService(tt.name); !slices.Equal(got, tt.want) {
			t.Errorf("LookupService(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
	if got := len(r.LookupService("x11")); got != 64 {
		t.Errorf("LookupService(x11) returned %d ports, want 64", got)
	}

	// The returned slice belongs to the caller.
	got := r.LookupService("https")
	got[0].Port = 1
	if r.LookupService("https")[0].Port != 443 {
		t.Error("LookupService returned shared state")
	}
}

func TestProtocols(t *testing.T) {
	r := testRegistry(t)

	for num, want := range map[uint8]string{1: "ICMP", 6: "TCP", 13: "ARGUS", 17: "UDP", 58: "ICMPv6", 61: "", 200: ""} {
		if got := r.ProtocolName(num); got != want {
			t.Errorf("ProtocolName(%d) = %q, want %q", num, got, want)
		}
	}
	if p, ok := r.Protocol(6); !ok || p.Keyword != "TCP" || p.Description != "Transmission Control" {
		t.Errorf("Protocol(6) = %+v, %v", p, ok)
	}

	for name, want := range map[string]uint8{"tcp": 6, "TCP": 6, "icmpv6": 58, "IPv6-ICMP": 58, "argus": 13} {
		if got, ok := r.LookupProtocol(name); !ok || got != want {
			t.Errorf("LookupProtocol(%q) = %d, %v, want %d", name, got, ok, want)
		}
	}
	if _, ok := r.LookupProtocol("nope"); ok {
		t.Error("LookupProtocol(nope) succeeded")
	}

	var numbers []uint8
	for p := range r.Protocols() {
		numbers = append(numbers, p.Number)
	}
	if !slices.Equal(numbers, []uint8{1, 6, 13, 17, 58}) {
		t.Errorf("Protocols = %v", numbers)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	services, _ := ParseServices(strings.NewReader(servicesCSV))
	protocols, _ := ParseProtocols(strings.NewReader(protocolsCSV))
	snap := &Snapshot{Version: "2026-11-25", Services: services, Protocols: protocols}

	files, err := snap.Files()
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: data}
	}
	r, err := Load(fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if r.Version() != "2026-11-25" {
		t.Errorf("Version = %q", r.Version())
	}
	want := snap.Registry()
	if r.ServiceCount() != want.ServiceCount() || r.ServiceName(ProtocolTCP, 6063) != "X11" || r.ProtocolName(58) != "ICMPv6" {
		t.Error("round trip lost data")
	}
}

func TestEmbedded(t *testing.T) {
	r := Embedded()
	if r.Version() == "" {
		t.Error("embedded snapshot has no version")
	}
	if r.ServiceCount() < 10000 {
		t.Errorf("embedded snapshot has only %d services", r.ServiceCount())
	}
	checks := map[[2]uint16]string{
		{6, 443}: "HTTPS", {17, 443}: "HTTPS", {6, 22}: "SSH", {17, 53}: "DNS",
		{17, 123}: "NTP", {6, 3389}: "RDP", {6, 445}: "SMB", {17, 1194}: "OpenVPN",
	}
	for k, want := range checks {
		if got := r.ServiceName(uint8(k[0]), k[1]); got != want {
			t.Errorf("ServiceName(%d, %d) = %q, want %q", k[0], k[1], got, want)
		}
	}
	for num, want := range map[uint8]string{1: "ICMP", 6: "TCP", 17: "UDP", 47: "GRE", 50: "ESP", 58: "ICMPv6", 132: "SCTP"} {
		if got := r.ProtocolName(num); got != want {
			t.Errorf("ProtocolName(%d) = %q, want %q", num, got, want)
		}
	}
	if Embedded() != r {
		t.Error("Embedded parsed the snapshot twice")
	}
}

func TestFetch(t *testing.T) {
	modified := time.Date(2026, 11, 25, 2, 6, 41, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-agent" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Path {
		case "/services.csv":
			w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
			_, _ = w.Write([]byte(servicesCSV))
		case "/protocols.csv":
			w.Header().Set("Last-Modified", modified.AddDate(0, -1, 0).Format(http.TimeFormat))
			_, _ = w.Write([]byte(protocolsCSV))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	snap, err := Fetch(ctx, srv.Client(), srv.URL+"/services.csv", srv.URL+"/protocols.csv", "test-agent")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if snap.Version != "2026-11-25" || len(snap.Services) != 11 || len(snap.Protocols) != 5 {
		t.Errorf("snapshot = %s, %d services, %d protocols", snap.Version, len(snap.Services), len(snap.Protocols))
	}

	_, err = Fetch(ctx, srv.Client(), srv.URL+"/services.csv", srv.URL+"/missing.csv", "test-agent")
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("Fetch with a missing file: err = %v", err)
	}
}

func TestWriteServicesRange(t *testing.T) {
	var buf bytes.Buffer
	err := WriteServices(&buf, []ServiceEntry{{Name: "x11", Protocol: ProtocolTCP, FirstPort: 6000, LastPort: 6063}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "x11,6000-6063,tcp") {
		t.Errorf("WriteServices = %q", buf.String())
	}
}
