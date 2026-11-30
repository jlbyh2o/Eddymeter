package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/collector"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/ingest"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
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

	// Each stage runs until its own context is canceled, so stop can shut
	// them down in order rather than all at once.
	stopCollector, stopDevices, stopInterfaces, stopWriter context.CancelFunc
	collectorDone, devicesDone, interfacesDone, writerDone chan struct{}
}

// startPipeline starts receiving flows. ctx bounds startup only; call stop
// to shut the pipeline down.
func startPipeline(ctx context.Context, logger *slog.Logger, cfg config.Config,
	pg *pgxpool.Pool, geo ingest.GeoLookup, knownPort func(protocol uint8, port uint16) bool,
) (*pipeline, error) {
	p := &pipeline{log: logger}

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

	addrs := cfg.FlowAddrs
	if len(addrs) == 0 {
		addrs = config.DefaultFlowAddrs
	}
	p.collector, err = collector.New(collector.Config{Listen: addrs}, p.gate, logger)
	if err == nil {
		// Listen now so a port that is already in use stops startup.
		err = p.collector.Listen()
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
