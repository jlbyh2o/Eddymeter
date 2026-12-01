package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/collector"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/settings/settingstest"
)

func newSettings(t *testing.T) *settings.Service {
	t.Helper()
	svc := settings.New(settings.Options{Store: settingstest.NewStore(), Logger: slog.New(slog.DiscardHandler)})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestRetentionApplier(t *testing.T) {
	svc := newSettings(t)
	var applied []int
	fail := false
	svc.AddApplier(retentionApplier(func(_ context.Context, days int) error {
		if fail {
			return errors.New("ClickHouse is unavailable")
		}
		applied = append(applied, days)
		return nil
	}))
	ctx := context.Background()

	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 14}); err != nil {
		t.Fatal(err)
	}
	// Other sections don't touch the retention.
	if _, err := svc.SetExport(ctx, settings.Export{RawRowCap: 10}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, []int{14}) {
		t.Errorf("applied = %v, want [14]", applied)
	}

	fail = true
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 60}); err == nil {
		t.Error("a retention that could not be applied was accepted")
	}
	if got := svc.Get().Retention.FlowDays; got != 14 {
		t.Errorf("retention = %d, want 14 kept", got)
	}
}

func TestHourlyRetentionApplier(t *testing.T) {
	svc := newSettings(t)
	var applied []int
	svc.AddApplier(hourlyRetentionApplier(func(_ context.Context, days int) error {
		applied = append(applied, days)
		return nil
	}))
	ctx := context.Background()
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 14, HourlyDays: 500}); err != nil {
		t.Fatal(err)
	}
	// A change to flow retention alone doesn't touch the rollup.
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 20, HourlyDays: 500}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, []int{500}) {
		t.Errorf("applied = %v, want [500]", applied)
	}
}

func TestPipelineAppliesListenAddrs(t *testing.T) {
	c, err := collector.New(collector.Config{Listen: []string{"127.0.0.1:0"}},
		flow.SinkFunc(func([]flow.Record) {}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	p := &pipeline{collector: c}

	svc := newSettings(t)
	svc.AddApplier(p.applySettings)

	// A free port is opened at once.
	free, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	freeAddr := free.LocalAddr().(*net.UDPAddr).AddrPort()
	_ = free.Close()
	if _, err := svc.SetCollection(context.Background(), settings.Collection{ListenAddrs: []string{freeAddr.String()}, SFlowListenAddrs: []string{}}); err != nil {
		t.Fatalf("SetCollection: %v", err)
	}
	if got := c.Addrs(); len(got) != 1 || got[0] != freeAddr {
		t.Fatalf("Addrs = %v, want [%v]", got, freeAddr)
	}

	// A port in use is rejected with the reason, and the collector keeps
	// its socket.
	busy, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	before := c.Addrs()
	_, err = svc.SetCollection(context.Background(), settings.Collection{ListenAddrs: []string{busy.LocalAddr().String()}, SFlowListenAddrs: []string{}})
	v, ok := errors.AsType[*settings.ValidationError](err)
	if !ok || v.Fields["listen_addrs"] == "" {
		t.Fatalf("SetCollection with a port in use = %v, want a listen_addrs error", err)
	}
	if got := c.Addrs(); !slices.Equal(got, before) {
		t.Errorf("Addrs = %v, want %v kept", got, before)
	}
	if problems := p.ListenProblems(); len(problems) != 0 {
		t.Errorf("ListenProblems = %v, want none: the old sockets are still open", problems)
	}
	if !slices.Equal(svc.Get().Collection.ListenAddrs, []string{freeAddr.String()}) {
		t.Errorf("a rejected change was saved: %v", svc.Get().Collection.ListenAddrs)
	}

	// With FLOWALYZER_FLOW_ADDRS set, saved changes don't move the
	// collector.
	p.listenOverridden = true
	if _, err := svc.SetCollection(context.Background(), settings.Collection{ListenAddrs: []string{busy.LocalAddr().String()}, SFlowListenAddrs: []string{}}); err != nil {
		t.Fatalf("SetCollection with an override: %v", err)
	}
	if got := c.Addrs(); !slices.Equal(got, before) {
		t.Errorf("Addrs = %v, want %v kept", got, before)
	}
	if got := p.ListenOverride(); !slices.Equal(got, []string{freeAddr.String()}) {
		t.Errorf("ListenOverride = %v", got)
	}
}

func TestPipelineAppliesSFlowListenAddrs(t *testing.T) {
	c, err := collector.New(collector.Config{Listen: []string{"127.0.0.1:0"}},
		flow.SinkFunc(func([]flow.Record) {}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	p := &pipeline{collector: c}
	svc := newSettings(t)
	svc.AddApplier(p.applySettings)

	freePort := func() string {
		t.Helper()
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		return conn.LocalAddr().String()
	}
	netflowAddr, sflowAddr := freePort(), freePort()
	if _, err := svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{sflowAddr},
	}); err != nil {
		t.Fatalf("SetCollection: %v", err)
	}
	if got := c.Addrs(); len(got) != 2 || got[0].String() != netflowAddr || got[1].String() != sflowAddr {
		t.Fatalf("Addrs = %v, want [%s %s]", got, netflowAddr, sflowAddr)
	}
	_, portText, _ := net.SplitHostPort(sflowAddr)
	if got := p.SFlowPorts(); len(got) != 1 || strconv.Itoa(int(got[0])) != portText {
		t.Errorf("SFlowPorts = %v, want [%s]", got, portText)
	}

	// A busy sFlow port is reported on the sFlow field.
	busy, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	_, err = svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{busy.LocalAddr().String()},
	})
	v, ok := errors.AsType[*settings.ValidationError](err)
	if !ok || v.Fields["sflow_listen_addrs"] == "" {
		t.Fatalf("SetCollection with a busy sFlow port = %v, want an sflow_listen_addrs error", err)
	}
	if got := p.SFlowPorts(); len(got) != 1 || strconv.Itoa(int(got[0])) != portText {
		t.Errorf("SFlowPorts after a failed change = %v, want [%s]", got, portText)
	}

	// A port in both lists, on different addresses, counts as a NetFlow
	// port.
	if _, err := svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{"127.0.0.2:" + mustPort(t, netflowAddr)},
	}); err != nil {
		t.Skipf("127.0.0.2 is not usable here: %v", err)
	}
	if got := p.SFlowPorts(); len(got) != 0 {
		t.Errorf("SFlowPorts = %v, want none: the port is also a NetFlow port", got)
	}

	// Without sFlow ports, sFlow is still accepted on the others.
	if _, err := svc.SetCollection(context.Background(), settings.Collection{ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{}}); err != nil {
		t.Fatal(err)
	}
	if got := p.SFlowPorts(); len(got) != 0 {
		t.Errorf("SFlowPorts = %v, want none", got)
	}
	if got := c.Addrs(); len(got) != 1 {
		t.Errorf("Addrs = %v, want only the NetFlow port", got)
	}
}

func mustPort(t *testing.T, addr string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestPipelineKeepsAPortThatFailedAtStartup(t *testing.T) {
	// Another program holds the sFlow port.
	held, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	freePort := func() string {
		t.Helper()
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		return conn.LocalAddr().String()
	}
	netflowAddr, sflowAddr := freePort(), held.LocalAddr().String()

	c, err := collector.New(collector.Config{Listen: []string{netflowAddr, sflowAddr}},
		flow.SinkFunc(func([]flow.Record) {}), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if errs := c.ListenAvailable(); len(errs) != 1 {
		t.Fatalf("ListenAvailable = %v, want one error", errs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	p := &pipeline{collector: c}
	svc := newSettings(t)
	svc.AddApplier(p.applySettings)
	if _, err := svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{sflowAddr},
	}); err != nil {
		t.Fatalf("SetCollection with the startup addresses: %v", err)
	}

	// Adding a port saves, though the sFlow port still can't be opened.
	extra := freePort()
	if _, err := svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr, extra}, SFlowListenAddrs: []string{sflowAddr},
	}); err != nil {
		t.Fatalf("SetCollection with a port that failed at startup: %v", err)
	}
	if got := p.Listening(); len(got) != 2 || got[1] != extra {
		t.Errorf("Listening = %v, want the new port added", got)
	}
	if problems := p.ListenProblems(); len(problems) != 1 || !strings.Contains(problems[0], "already in use") {
		t.Errorf("ListenProblems = %v, want the held sFlow port", problems)
	}
	if got := p.SFlowPorts(); len(got) != 0 {
		t.Errorf("SFlowPorts = %v, want none: the sFlow port isn't open", got)
	}

	// A newly added port in use is still reported on its field.
	other, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	_, err = svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr, extra, other.LocalAddr().String()}, SFlowListenAddrs: []string{sflowAddr},
	})
	if v, ok := errors.AsType[*settings.ValidationError](err); !ok || v.Fields["listen_addrs"] == "" {
		t.Fatalf("SetCollection with a new port in use = %v, want a listen_addrs error", err)
	}

	// Once the port is free, a retry opens it.
	_ = held.Close()
	p.RetryListen()
	if problems := p.ListenProblems(); len(problems) != 0 {
		t.Errorf("ListenProblems after a retry = %v, want none", problems)
	}
	if got := p.SFlowPorts(); len(got) != 1 || strconv.Itoa(int(got[0])) != mustPort(t, sflowAddr) {
		t.Errorf("SFlowPorts after a retry = %v, want [%s]", got, mustPort(t, sflowAddr))
	}
}

// When saving fails, the collector goes back to the saved addresses, even
// one that was already failing and still is.
func TestPipelineUndoesListenAddrsWhenSaveFails(t *testing.T) {
	// Another program holds the sFlow port.
	held, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	freePort := func() string {
		t.Helper()
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		return conn.LocalAddr().String()
	}
	netflowAddr, sflowAddr := freePort(), held.LocalAddr().String()

	c, err := collector.New(collector.Config{Listen: []string{netflowAddr, sflowAddr}},
		flow.SinkFunc(func([]flow.Record) {}), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if errs := c.ListenAvailable(); len(errs) != 1 {
		t.Fatalf("ListenAvailable = %v, want one error", errs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	p := &pipeline{collector: c}
	store := settingstest.NewStore()
	svc := settings.New(settings.Options{Store: store, Logger: slog.New(slog.DiscardHandler)})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc.AddApplier(p.applySettings)
	saved := settings.Collection{ListenAddrs: []string{netflowAddr}, SFlowListenAddrs: []string{sflowAddr}}
	if _, err := svc.SetCollection(context.Background(), saved); err != nil {
		t.Fatalf("SetCollection with the startup addresses: %v", err)
	}
	listening := p.Listening()

	// Replace the failing sFlow port with a free one, but fail the save.
	store.FailSaves(true)
	_, err = svc.SetCollection(context.Background(), settings.Collection{
		ListenAddrs: []string{netflowAddr, freePort()}, SFlowListenAddrs: []string{},
	})
	if !errors.Is(err, settingstest.ErrSaveFailed) {
		t.Fatalf("SetCollection with a failing save = %v, want %v", err, settingstest.ErrSaveFailed)
	}
	if got, want := c.ListenConfig(), []string{netflowAddr, sflowAddr}; !slices.Equal(got, want) {
		t.Errorf("ListenConfig = %v, want the saved %v", got, want)
	}
	if got := p.Listening(); !slices.Equal(got, listening) {
		t.Errorf("Listening = %v, want %v", got, listening)
	}
	if problems := p.ListenProblems(); len(problems) != 1 || !strings.Contains(problems[0], "already in use") {
		t.Errorf("ListenProblems = %v, want the held sFlow port", problems)
	}
	if got := svc.Get().Collection; !slices.Equal(got.AllListenAddrs(), saved.AllListenAddrs()) {
		t.Errorf("settings = %+v, want %+v kept", got, saved)
	}

	// Once the port is free, a retry opens it.
	_ = held.Close()
	p.RetryListen()
	if problems := p.ListenProblems(); len(problems) != 0 {
		t.Errorf("ListenProblems after a retry = %v, want none", problems)
	}
}
