package collector

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// expectRecords sends one packet with n records to addr and waits until the
// sink holds want records in total.
func expectRecords(t *testing.T, s *sink, addr netip.AddrPort, n, want int) {
	t.Helper()
	send(t, addr, ipfixPacket(n))
	s.waitFor(t, want)
}

// busyPort holds a UDP port open for the test.
func busyPort(t *testing.T) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

func TestSetListenAddsAndRemovesSockets(t *testing.T) {
	s := newSink()
	c, _ := startCollector(t, Config{FlushInterval: 5 * time.Millisecond}, s)
	first := c.Addrs()[0]

	if err := c.SetListen([]string{"127.0.0.1:0", "127.0.0.1:0"}); err != nil {
		t.Fatalf("SetListen: %v", err)
	}
	addrs := c.Addrs()
	if len(addrs) != 2 || addrs[0] != first || addrs[1] == first {
		t.Fatalf("Addrs after adding = %v, want %v kept and a new port", addrs, first)
	}
	expectRecords(t, s, first, 1, 1)
	expectRecords(t, s, addrs[1], 2, 3)

	// Removing the second address closes its socket and keeps the first.
	if err := c.SetListen([]string{"127.0.0.1:0"}); err != nil {
		t.Fatalf("SetListen: %v", err)
	}
	if got := c.Addrs(); !slices.Equal(got, []netip.AddrPort{first}) {
		t.Fatalf("Addrs after removing = %v, want [%v]", got, first)
	}
	if conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(addrs[1])); err != nil {
		t.Errorf("the removed port is still in use: %v", err)
	} else {
		_ = conn.Close()
	}
	expectRecords(t, s, first, 1, 4)
	if got := c.ListenConfig(); !slices.Equal(got, []string{"127.0.0.1:0"}) {
		t.Errorf("ListenConfig = %v", got)
	}
}

func TestSetListenKeepsOldSocketsWhenAPortIsInUse(t *testing.T) {
	s := newSink()
	c, _ := startCollector(t, Config{FlushInterval: 5 * time.Millisecond}, s)
	first := c.Addrs()[0]
	busy := busyPort(t)

	// Adding a port in use fails and changes nothing.
	err := c.SetListen([]string{"127.0.0.1:0", busy.String()})
	listenErr, ok := errors.AsType[*ListenError](err)
	if !ok || listenErr.Addr != busy.String() {
		t.Fatalf("SetListen with a port in use = %v, want a ListenError for %v", err, busy)
	}
	if want := fmt.Sprintf("UDP port %d is already in use by another program.", busy.Port()); listenErr.Reason() != want {
		t.Errorf("Reason() = %q, want %q", listenErr.Reason(), want)
	}
	if got := c.Addrs(); !slices.Equal(got, []netip.AddrPort{first}) {
		t.Fatalf("Addrs = %v, want [%v]", got, first)
	}
	expectRecords(t, s, first, 1, 1)

	// Replacing the socket with one on a port in use fails too, and the
	// old socket keeps receiving.
	if err := c.SetListen([]string{busy.String()}); err == nil {
		t.Fatal("SetListen with a port in use succeeded")
	}
	if got := c.Addrs(); !slices.Equal(got, []netip.AddrPort{first}) {
		t.Fatalf("Addrs = %v, want [%v]", got, first)
	}
	expectRecords(t, s, first, 1, 2)
	if got := c.ListenConfig(); !slices.Equal(got, []string{"127.0.0.1:0"}) {
		t.Errorf("ListenConfig = %v, want the old addresses", got)
	}
}

func TestSetListenReplacesAConflictingAddress(t *testing.T) {
	s := newSink()
	c, _ := startCollector(t, Config{FlushInterval: 5 * time.Millisecond}, s)
	first := c.Addrs()[0]

	// The same port, written differently: it can only be opened once the
	// old socket is closed.
	if err := c.SetListen([]string{first.String()}); err != nil {
		t.Fatalf("SetListen: %v", err)
	}
	if got := c.Addrs(); !slices.Equal(got, []netip.AddrPort{first}) {
		t.Fatalf("Addrs = %v, want [%v]", got, first)
	}
	expectRecords(t, s, first, 1, 1)

	// When the replacement fails after the old socket was closed, the old
	// socket is opened again on the same port.
	busy := busyPort(t)
	if err := c.SetListen([]string{"127.0.0.1:0", busy.String()}); err == nil {
		t.Fatal("SetListen with a port in use succeeded")
	}
	if got := c.Addrs(); !slices.Equal(got, []netip.AddrPort{first}) {
		t.Fatalf("Addrs after a failed change = %v, want [%v]", got, first)
	}
	expectRecords(t, s, first, 1, 2)
}

func TestSetListenBeforeListenAndAfterStop(t *testing.T) {
	c, err := New(Config{Listen: []string{"127.0.0.1:0"}}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetListen(nil); err == nil {
		t.Error("SetListen accepted no addresses")
	}
	if err := c.SetListen([]string{"127.0.0.1:9", "127.0.0.1:9"}); err == nil {
		t.Error("SetListen accepted a repeated address")
	}
	if err := c.SetListen([]string{"127.0.0.1:0", "127.0.0.1:0"}); err != nil {
		t.Fatalf("SetListen before Listen: %v", err)
	}
	if len(c.Addrs()) != 0 {
		t.Errorf("SetListen before Listen opened sockets: %v", c.Addrs())
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	if got := len(c.Addrs()); got != 2 {
		t.Errorf("Listen opened %d sockets, want 2", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.SetListen([]string{"127.0.0.1:0"}); err == nil {
		t.Error("SetListen after Run returned succeeded")
	}
}

func TestListenErrorReason(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{syscall.EACCES, "not allowed to listen on UDP port 514"},
		{syscall.EADDRNOTAVAIL, "has no address 192.0.2.1:514"},
		{errors.New("boom"), "can't listen on UDP 192.0.2.1:514: boom"},
	} {
		e := &ListenError{Addr: "192.0.2.1:514", Err: tc.err}
		if !strings.Contains(e.Reason(), tc.want) {
			t.Errorf("Reason() = %q, want it to contain %q", e.Reason(), tc.want)
		}
	}
}

func TestSetListenKeepsSocketsOpenForOtherErrors(t *testing.T) {
	c, _ := startCollector(t, Config{}, newSink())
	c.mu.Lock()
	before := c.listeners[0].conn
	c.mu.Unlock()

	// 192.0.2.1 is not an address of this host. The failure has nothing to
	// do with the socket being removed, so that socket is never closed.
	err := c.SetListen([]string{"192.0.2.1:2055"})
	if _, ok := errors.AsType[*ListenError](err); !ok {
		t.Fatalf("SetListen = %v, want a ListenError", err)
	}
	c.mu.Lock()
	after := c.listeners[0].conn
	c.mu.Unlock()
	if after != before {
		t.Error("the old socket was closed and opened again")
	}
}

func TestListenAvailableStartsWithTheAddressesThatWork(t *testing.T) {
	busy := busyPort(t)
	s := newSink()
	c, err := New(Config{Listen: []string{busy.String(), "127.0.0.1:0"}, FlushInterval: 5 * time.Millisecond}, s, discard)
	if err != nil {
		t.Fatal(err)
	}
	errs := c.ListenAvailable()
	if len(errs) != 1 {
		t.Fatalf("ListenAvailable = %v, want one error", errs)
	}
	failures := c.ListenFailures()
	if len(failures) != 1 || failures[0].Addr != busy.String() || !strings.Contains(failures[0].Reason(), "already in use") {
		t.Fatalf("ListenFailures = %v", failures)
	}
	addrs := c.Addrs()
	if len(addrs) != 1 {
		t.Fatalf("Addrs = %v, want the one free address", addrs)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	}()
	expectRecords(t, s, addrs[0], 1, 1)

	// A successful change clears the failures.
	if err := c.SetListen([]string{"127.0.0.1:0"}); err != nil {
		t.Fatalf("SetListen: %v", err)
	}
	if f := c.ListenFailures(); len(f) != 0 {
		t.Errorf("ListenFailures after a successful change = %v", f)
	}
	if got := c.Addrs(); !slices.Equal(got, addrs) {
		t.Errorf("Addrs = %v, want %v kept", got, addrs)
	}
}

func TestListenAvailableWithNoAddressThatWorks(t *testing.T) {
	busy := busyPort(t)
	c, err := New(Config{Listen: []string{busy.String()}}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	if errs := c.ListenAvailable(); len(errs) != 1 {
		t.Fatalf("ListenAvailable = %v", errs)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	// The collector runs without sockets and can be given working ones.
	if err := c.SetListen([]string{"127.0.0.1:0"}); err != nil {
		t.Fatalf("SetListen: %v", err)
	}
	if len(c.Addrs()) != 1 || len(c.ListenFailures()) != 0 {
		t.Errorf("Addrs = %v, failures = %v", c.Addrs(), c.ListenFailures())
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run = %v", err)
	}
	if errs := c.ListenAvailable(); len(errs) != 1 {
		t.Errorf("ListenAvailable after Run = %v, want an error", errs)
	}
}
