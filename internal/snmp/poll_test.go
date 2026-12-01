package snmp

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// fastPoll keeps failing polls short.
var fastPoll = PollOptions{Timeout: 200 * time.Millisecond, Retries: 1}

func v2c(community string) Credentials { return Credentials{Version: V2c, Community: community} }

func TestPollV2c(t *testing.T) {
	agent := newV2cAgent(t, "s3cret", routerTable)
	got, err := Poll(context.Background(), agent.target(v2c("s3cret")), fastPoll)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if !slices.Equal(got.Interfaces, routerInterfaces) {
		t.Errorf("Poll =\n%+v\nwant\n%+v", got.Interfaces, routerInterfaces)
	}
	// routerTable has no system group; the poll succeeds without it.
	if got.System != (System{}) {
		t.Errorf("System = %+v, want none", got.System)
	}
}

func TestPollReadsSystem(t *testing.T) {
	tests := []struct {
		name string
		vars []gosnmp.SnmpPDU
		want System
	}{
		{"both", systemGroup("1.3.6.1.4.1.14988.1", "RouterOS RB5009UG+S+"),
			System{ObjectID: "1.3.6.1.4.1.14988.1", Descr: "RouterOS RB5009UG+S+"}},
		{"cleaned up", []gosnmp.SnmpPDU{
			{Name: oidSysDescr, Type: gosnmp.OctetString, Value: []byte(" Linux gw 6.6.73\r\n" + strings.Repeat("x", 300))},
			{Name: oidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.8072.3.2.10"},
		}, System{ObjectID: "1.3.6.1.4.1.8072.3.2.10", Descr: ("Linux gw 6.6.73  " + strings.Repeat("x", 300))[:maxSysDescrLength]}},
		{"wrong types", []gosnmp.SnmpPDU{
			{Name: oidSysDescr, Type: gosnmp.Integer, Value: 5},
			{Name: oidSysObjectID, Type: gosnmp.OctetString, Value: []byte("1.3.6.1.4.1.9")},
		}, System{}},
		{"descr only", []gosnmp.SnmpPDU{
			{Name: oidSysDescr, Type: gosnmp.OctetString, Value: []byte("Switch")},
		}, System{Descr: "Switch"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := newV2cAgent(t, "public", append(slices.Clone(routerTable), tt.vars...))
			got, err := Poll(context.Background(), agent.target(v2c("public")), fastPoll)
			if err != nil {
				t.Fatalf("Poll: %v", err)
			}
			if got.System != tt.want || !slices.Equal(got.Interfaces, routerInterfaces) {
				t.Errorf("Poll = %+v, want system %+v", got, tt.want)
			}
		})
	}
}

func TestPollWithoutIfXTable(t *testing.T) {
	agent := newV2cAgent(t, "public", ifTable(
		testRow{idx: 3, descr: "GigabitEthernet0/3", speed: 100_000_000, noIfX: true},
		testRow{idx: 4, descr: " Port\x00 4\n", speed: 4_294_967_295, noIfX: true},
	))
	got, err := Poll(context.Background(), agent.target(v2c("public")), fastPoll)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	want := []Interface{
		{IfIndex: 3, Name: "GigabitEthernet0/3", Speed: 100_000_000},
		// Control characters are cleaned up; the ifSpeed maximum means
		// "unknown" without ifHighSpeed.
		{IfIndex: 4, Name: "Port  4"},
	}
	if !slices.Equal(got.Interfaces, want) {
		t.Errorf("Poll = %+v, want %+v", got, want)
	}
}

func TestPollShortensLongStrings(t *testing.T) {
	long := strings.Repeat("é", 300)
	agent := newV2cAgent(t, "public", ifTable(testRow{idx: 1, name: long, descr: "x", alias: long + "\xff"}))
	got, err := Poll(context.Background(), agent.target(v2c("public")), fastPoll)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if n := len([]rune(got.Interfaces[0].Name)); n != maxNameLength {
		t.Errorf("name has %d characters, want %d", n, maxNameLength)
	}
	if n := len([]rune(got.Interfaces[0].Description)); n != maxDescriptionLength {
		t.Errorf("description has %d characters, want %d", n, maxDescriptionLength)
	}
}

func TestPollWrongCommunityTimesOut(t *testing.T) {
	agent := newV2cAgent(t, "right", routerTable)
	_, err := Poll(context.Background(), agent.target(v2c("wrong")), fastPoll)
	var pe *PollError
	if !errors.As(err, &pe) {
		t.Fatalf("Poll error = %v, want a PollError", err)
	}
	for _, want := range []string{"no response from 127.0.0.1:", "2 tries of 200ms", "check the community"} {
		if !strings.Contains(pe.Message, want) {
			t.Errorf("message %q doesn't contain %q", pe.Message, want)
		}
	}
	if n := agent.requests.Load(); n != 2 {
		t.Errorf("agent got %d requests, want 2 (one retry)", n)
	}
}

func TestPollNoAgent(t *testing.T) {
	ap := unusedAddr(t)
	_, err := Poll(context.Background(), Target{Addr: ap.Addr(), Port: ap.Port(), Credentials: v2c("public")}, fastPoll)
	var pe *PollError
	if !errors.As(err, &pe) {
		t.Fatalf("Poll error = %v, want a PollError", err)
	}
	// On loopback the kernel reports the closed port; elsewhere the request
	// just times out.
	if !strings.Contains(pe.Message, "refused") && !strings.Contains(pe.Message, "no response") {
		t.Errorf("message = %q", pe.Message)
	}
}

func TestPollEmptyTable(t *testing.T) {
	agent := newV2cAgent(t, "public", nil)
	_, err := Poll(context.Background(), agent.target(v2c("public")), fastPoll)
	if err == nil || !strings.Contains(err.Error(), "reported no interfaces") {
		t.Errorf("Poll error = %v, want no interfaces", err)
	}
}

func TestPollCanceled(t *testing.T) {
	agent := newV2cAgent(t, "public", routerTable)
	agent.silent.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Poll(ctx, agent.target(v2c("public")), PollOptions{Timeout: 5 * time.Second, Retries: 3})
	if err == nil {
		t.Fatal("Poll succeeded")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Poll took %v after its context ended", elapsed)
	}
}

func v3User(level gosnmp.SnmpV3MsgFlags) *gosnmp.UsmSecurityParameters {
	sp := &gosnmp.UsmSecurityParameters{
		UserName: "eddymeter", AuthenticationProtocol: gosnmp.NoAuth, PrivacyProtocol: gosnmp.NoPriv,
	}
	if level&gosnmp.AuthNoPriv != 0 {
		sp.AuthenticationProtocol, sp.AuthenticationPassphrase = gosnmp.SHA256, "auth-pass-1"
	}
	if level&gosnmp.AuthPriv == gosnmp.AuthPriv {
		sp.PrivacyProtocol, sp.PrivacyPassphrase = gosnmp.AES, "priv-pass-1"
	}
	return sp
}

var v3AuthPriv = Credentials{
	Version: V3, SecurityLevel: AuthPriv, Username: "eddymeter",
	AuthProtocol: AuthSHA256, AuthKey: "auth-pass-1", PrivProtocol: PrivAES, PrivKey: "priv-pass-1",
}

func TestPollV3(t *testing.T) {
	tests := []struct {
		name  string
		level gosnmp.SnmpV3MsgFlags
		creds Credentials
	}{
		{"authPriv", gosnmp.AuthPriv, v3AuthPriv},
		{"authNoPriv", gosnmp.AuthNoPriv, Credentials{
			Version: V3, SecurityLevel: AuthNoPriv, Username: "eddymeter", AuthProtocol: AuthSHA256, AuthKey: "auth-pass-1",
		}},
		{"noAuthNoPriv", gosnmp.NoAuthNoPriv, Credentials{Version: V3, SecurityLevel: NoAuthNoPriv, Username: "eddymeter"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := newV3Agent(t, v3User(tt.level), tt.level, routerTable)
			got, err := Poll(context.Background(), agent.target(tt.creds), fastPoll)
			if err != nil {
				t.Fatalf("Poll: %v", err)
			}
			if !slices.Equal(got.Interfaces, routerInterfaces) {
				t.Errorf("Poll = %+v", got)
			}
		})
	}
}

func TestPollV3Errors(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Credentials)
		want   string
	}{
		{"unknown user", func(c *Credentials) { c.Username = "nobody" }, "rejected the SNMPv3 credentials"},
		{"wrong privacy key", func(c *Credentials) { c.PrivKey = "wrong-pass" }, "rejected the SNMPv3 credentials"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := newV3Agent(t, v3User(gosnmp.AuthPriv), gosnmp.AuthPriv, routerTable)
			creds := v3AuthPriv
			tt.change(&creds)
			_, err := Poll(context.Background(), agent.target(creds), fastPoll)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Poll error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDescribeErrors(t *testing.T) {
	target := Target{Addr: netip.MustParseAddr("192.0.2.1"), Credentials: v3AuthPriv, Port: 161}
	tests := []struct {
		err  error
		want string
	}{
		{gosnmp.ErrWrongDigest, "authentication failed: check the authentication protocol and key"},
		{gosnmp.ErrUnknownUsername, `doesn't know the SNMPv3 user "eddymeter"`},
		{gosnmp.ErrDecryption, "check the privacy protocol and key"},
		{gosnmp.ErrUnknownSecurityLevel, "doesn't allow this security level"},
		{gosnmp.ErrNotInTimeWindow, "time window"},
		{errTooMany, "more than 10000 interfaces"},
		{errors.New("boom"), "SNMP request to 192.0.2.1:161 failed: boom"},
	}
	for _, tt := range tests {
		err := describe(context.Background(), target, fastPoll, tt.err)
		if !strings.Contains(err.Error(), tt.want) || !errors.Is(err, tt.err) {
			t.Errorf("describe(%v) = %v, want %q", tt.err, err, tt.want)
		}
	}
}
