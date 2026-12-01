package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"sync"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/collector"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/ingest"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/setuphelp"
	"github.com/jlbyh2o/Flowalyzer/internal/store/clickhouse"
)

// pipeline is the flow ingest path:
//
//	collector → device gate → enricher → interface discovery → batch writer → ClickHouse
//
// plus the device service, which feeds the gate and records new exporters,
// and the interface service, which records the interfaces seen in flows and
// suggests their roles.
type pipeline struct {
	log        *slog.Logger
	devices    *devices.Service
	interfaces *interfaces.Service
	collector  *collector.Collector
	gate       *ingest.Gate
	writer     *ingest.Writer
	conn       driver.Conn

	// listenOverridden is set when FLOWALYZER_FLOW_ADDRS sets the listen
	// addresses, so the settings don't.
	listenOverridden bool

	// collection holds the configured listen addresses, for SFlowPorts.
	collectionMu sync.Mutex
	collection   settings.Collection

	// Each stage runs until its own context is canceled, so stop can shut
	// them down in order rather than all at once.
	stopCollector, stopDevices, stopInterfaces, stopWriter context.CancelFunc
	collectorDone, devicesDone, interfacesDone, writerDone chan struct{}
}

// startPipeline starts receiving flows on the listen addresses from the
// collection settings, unless FLOWALYZER_FLOW_ADDRS overrides them. ctx
// bounds startup only; call stop to shut the pipeline down.
func startPipeline(ctx context.Context, logger *slog.Logger, cfg config.Config,
	pg *pgxpool.Pool, geo ingest.GeoLookup, knownPort func(protocol uint8, port uint16) bool,
	collection settings.Collection,
) (*pipeline, error) {
	p := &pipeline{log: logger, listenOverridden: len(cfg.FlowAddrs) > 0}
	if !p.listenOverridden {
		p.collection = collection.Clone()
	}

	p.devices = devices.New(devices.Options{Store: devices.NewPostgresStore(pg), Logger: logger})
	if err := p.devices.Load(ctx); err != nil {
		return nil, fmt.Errorf("load devices: %w", err)
	}
	p.interfaces = interfaces.New(interfaces.Options{Store: interfaces.NewPostgresStore(pg), Logger: logger})
	if err := p.interfaces.Load(ctx); err != nil {
		return nil, fmt.Errorf("load interfaces: %w", err)
	}

	conn, err := clickhouse.OpenConn(ctx, cfg.ClickHouseURL)
	if err != nil {
		return nil, err
	}
	p.conn = conn
	p.writer = ingest.NewWriter(clickhouse.NewFlowInserter(conn), ingest.WriterConfig{}, logger)
	p.stopWriter, p.writerDone = goRun(p.writer.Run)

	// The enricher adds AS numbers and countries, scales counts by the
	// sampling rate, and picks each record's service port.
	enricher := ingest.NewEnricher(geo, ingest.WithKnownPorts(knownPort))
	p.gate = ingest.NewGate(p.devices, flow.SinkFunc(func(records []flow.Record) {
		enricher.Enrich(records)
		p.interfaces.Observe(records)
		p.writer.Push(records)
	}))

	addrs := collection.AllListenAddrs()
	if p.listenOverridden {
		addrs = cfg.FlowAddrs
	}
	p.collector, err = collector.New(collector.Config{Listen: addrs}, p.gate, logger)
	if err == nil {
		if p.listenOverridden {
			// Listen now so a port that is already in use stops startup.
			err = p.collector.Listen()
		} else {
			// Ports from the settings that can't be opened don't stop
			// startup: the web UI must come up so an admin can change them.
			for _, e := range p.collector.ListenAvailable() {
				logger.Error("could not open a flow port; change it on the Settings page",
					slog.Any("error", e))
			}
		}
	}
	if err != nil {
		p.stopWriter()
		<-p.writerDone
		_ = conn.Close()
		return nil, err
	}

	p.devices.SetStatsSource(p.collector)
	p.stopDevices, p.devicesDone = goRun(p.devices.Run)
	p.stopInterfaces, p.interfacesDone = goRun(p.interfaces.Run)
	p.stopCollector, p.collectorDone = goRun(func(ctx context.Context) {
		if err := p.collector.Run(ctx); err != nil {
			logger.Error("flow collector stopped", slog.Any("error", err))
		}
	})
	return p, nil
}

// applySettings is a settings.Applier that moves the collector to new
// listen addresses. If a newly added one can't be opened, the collector
// keeps its old addresses and the change is rejected with the reason. An
// address that already could not be opened, for example at startup, and
// still can't doesn't block the change; ListenProblems keeps reporting it.
//
// When undoing a change that could not be saved, an address that can't be
// opened doesn't stop the collector from going back to the saved addresses;
// ListenProblems reports it.
func (p *pipeline) applySettings(ctx context.Context, old, next settings.Settings) error {
	if p.listenOverridden {
		return nil
	}
	nextAddrs := next.Collection.AllListenAddrs()
	var undoErr error
	switch {
	case slices.Equal(old.Collection.AllListenAddrs(), nextAddrs):
	case settings.Undoing(ctx):
		// The old settings stay saved, so describe them even if the
		// collector can't be moved back.
		undoErr = p.collector.RestoreListen(nextAddrs)
	default:
		err := p.collector.SetListen(nextAddrs)
		if listenErr, ok := errors.AsType[*collector.ListenError](err); ok {
			field := "listen_addrs"
			if slices.Contains(next.Collection.SFlowListenAddrs, listenErr.Addr) {
				field = "sflow_listen_addrs"
			}
			return settings.FieldError(field, listenErr.Reason())
		}
		if err != nil {
			return err
		}
	}
	p.collectionMu.Lock()
	p.collection = next.Collection.Clone()
	p.collectionMu.Unlock()
	return undoErr
}

// SFlowPorts returns the ports of the configured sFlow listen addresses
// that the collector is listening on. Every port accepts sFlow; these are
// the ones meant for it. A port that is also a NetFlow and IPFIX port (on
// another address) is left out. It returns nil when FLOWALYZER_FLOW_ADDRS
// sets the listen addresses, since that list doesn't say which port is for
// what.
func (p *pipeline) SFlowPorts() []uint16 {
	p.collectionMu.Lock()
	c := p.collection
	p.collectionMu.Unlock()
	netflow := listenPorts(c.ListenAddrs)
	listening := setuphelp.ListenPorts(p.collector.Addrs())
	var out []uint16
	for _, port := range listenPorts(c.SFlowListenAddrs) {
		if slices.Contains(listening, port) && !slices.Contains(netflow, port) {
			out = append(out, port)
		}
	}
	return out
}

// listenPorts returns the sorted, distinct ports of listen addresses.
func listenPorts(addrs []string) []uint16 {
	var out []uint16
	for _, a := range addrs {
		_, portText, err := net.SplitHostPort(a)
		if err != nil {
			continue
		}
		if port, err := strconv.ParseUint(portText, 10, 16); err == nil && !slices.Contains(out, uint16(port)) {
			out = append(out, uint16(port))
		}
	}
	slices.Sort(out)
	return out
}

// ListenOverride returns the listen addresses set by FLOWALYZER_FLOW_ADDRS,
// or nil if it is not set.
func (p *pipeline) ListenOverride() []string {
	if !p.listenOverridden {
		return nil
	}
	return p.collector.ListenConfig()
}

// ListenProblems explains, for each configured listen address the collector
// could not open, why not.
func (p *pipeline) ListenProblems() []string {
	failures := p.collector.ListenFailures()
	out := make([]string, len(failures))
	for i, f := range failures {
		out[i] = f.Reason()
	}
	return out
}

// RetryListen tries again to open the configured listen addresses that
// could not be opened.
func (p *pipeline) RetryListen() {
	p.collector.RetryFailed()
}

// Listening returns the local addresses of the collector's sockets.
func (p *pipeline) Listening() []string {
	addrs := p.collector.Addrs()
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = a.String()
	}
	return out
}

// goRun runs fn in a goroutine with its own context. It returns the
// function that cancels the context and a channel closed when fn returns.
func goRun(fn func(context.Context)) (context.CancelFunc, chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(ctx)
	}()
	return cancel, done
}

// stop shuts the pipeline down: the collector first, which passes on the
// records it has already received; then the device and interface services,
// which save the latest exporter and interface activity; then the writer, which inserts the records
// it holds; and finally the ClickHouse connection.
func (p *pipeline) stop() {
	p.stopCollector()
	<-p.collectorDone
	p.stopDevices()
	<-p.devicesDone
	p.stopInterfaces()
	<-p.interfacesDone
	p.stopWriter()
	<-p.writerDone
	if err := p.conn.Close(); err != nil {
		p.log.Warn("could not close the ClickHouse connection", slog.Any("error", err))
	}
	gs, ws := p.gate.Stats(), p.writer.Stats()
	p.log.Info("flow ingest stopped",
		slog.Uint64("flows_written", ws.Written),
		slog.Uint64("flows_dropped", ws.Dropped),
		slog.Uint64("flows_from_unapproved_devices", gs.Pending+gs.Ignored+gs.Unknown))
}
