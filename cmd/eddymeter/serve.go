package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/api"
	"github.com/jlbyh2o/Eddymeter/internal/audit"
	"github.com/jlbyh2o/Eddymeter/internal/auth"
	"github.com/jlbyh2o/Eddymeter/internal/backup"
	"github.com/jlbyh2o/Eddymeter/internal/config"
	"github.com/jlbyh2o/Eddymeter/internal/explore"
	"github.com/jlbyh2o/Eddymeter/internal/health"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/namesync"
	"github.com/jlbyh2o/Eddymeter/internal/query"
	"github.com/jlbyh2o/Eddymeter/internal/refdata"
	"github.com/jlbyh2o/Eddymeter/internal/savedviews"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/storage"
	"github.com/jlbyh2o/Eddymeter/internal/store"
	"github.com/jlbyh2o/Eddymeter/internal/store/clickhouse"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
	"github.com/jlbyh2o/Eddymeter/internal/tlscert"
	"github.com/jlbyh2o/Eddymeter/internal/updates"
	"github.com/jlbyh2o/Eddymeter/internal/version"
	"github.com/jlbyh2o/Eddymeter/internal/webui"
	"github.com/jlbyh2o/Eddymeter/internal/wizard"
)

const (
	// databaseWaitTimeout is how long startup waits for each database.
	databaseWaitTimeout = 2 * time.Minute
	shutdownTimeout     = 15 * time.Second
)

func serve() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	logger.Info("eddymeter starting", slog.String("version", version.Version))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pg, err := openPostgres(ctx, logger, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer pg.Close()

	ch, err := openClickHouse(ctx, logger, cfg.ClickHouseURL)
	if err != nil {
		return err
	}
	defer func() { _ = ch.Close() }()

	// Secrets stored in PostgreSQL, such as TOTP keys, SNMP credentials,
	// and reference data keys, are encrypted with a key kept in the data directory.
	box, err := secrets.LoadOrCreateBox(filepath.Join(cfg.DataDir, secrets.KeyFile))
	if err != nil {
		return fmt.Errorf("load the encryption key: %w", err)
	}

	appSettings := settings.New(settings.Options{Store: settings.NewPostgresStore(pg), Secrets: box, Logger: logger})
	if err := appSettings.Load(ctx); err != nil {
		return err
	}
	if err := applyFlowRetention(ctx, logger, ch, appSettings.Get().Retention.FlowDays); err != nil {
		// Not fatal: the flows table keeps its previous retention.
		logger.Error("could not apply the flow retention setting", slog.Any("error", err))
	}
	appSettings.AddApplier(retentionApplier(func(ctx context.Context, days int) error {
		return applyFlowRetention(ctx, logger, ch, days)
	}))
	if err := applyHourlyRetention(ctx, logger, ch, appSettings.Get().Retention.HourlyDays); err != nil {
		// Not fatal: the hourly rollup keeps its previous retention.
		logger.Error("could not apply the hourly retention setting", slog.Any("error", err))
	}
	appSettings.AddApplier(hourlyRetentionApplier(func(ctx context.Context, days int) error {
		return applyHourlyRetention(ctx, logger, ch, days)
	}))

	setupWizard := wizard.New(wizard.Options{Store: settings.NewPostgresStore(pg)})
	if err := setupWizard.Load(ctx); err != nil {
		return err
	}

	// Reference data (AS, country, and service names) is downloaded in the
	// background; without internet access, lookups return "unknown".
	refs := refdata.New(refdata.Options{
		DataDir: cfg.DataDir,
		Store:   refdata.NewPostgresStore(pg),
		Logger:  logger,
		Geo:     geoConfig(appSettings.Get().ReferenceData),
	})
	refs.Load(ctx)
	appSettings.Subscribe(func(_, next settings.Settings) { refs.SetGeoConfig(geoConfig(next.ReferenceData)) })
	refsDone := make(chan struct{})
	go func() {
		defer close(refsDone)
		refs.Run(ctx)
	}()
	defer func() {
		stop()
		<-refsDone
	}()

	// Check for a newer release about once a day, while the setting is
	// on, so admins can be told; upgrading stays a manual compose pull.
	updateChecker := updates.New(updates.Options{
		Enabled: func() bool { return appSettings.Get().Updates.Check },
		Logger:  logger,
	})
	appSettings.Subscribe(func(old, next settings.Settings) {
		if next.Updates.Check && !old.Updates.Check {
			updateChecker.Wake()
		}
	})
	go updateChecker.Run(ctx)

	authn, err := auth.NewService(auth.NewPostgresStore(pg), auth.Options{Logger: logger, Secrets: box})
	if err != nil {
		return err
	}
	go authn.Run(ctx)
	if err := completeExistingInstall(ctx, logger, authn, setupWizard); err != nil {
		return err
	}

	subnetLabels := labels.NewService(labels.NewPostgresStore(pg), labels.Options{Logger: logger})
	if err := subnetLabels.Load(ctx); err != nil {
		return err
	}
	go subnetLabels.Run(ctx)

	// The audit log records configuration changes and sign-ins, and drops
	// entries older than its retention setting.
	auditLog := audit.NewService(audit.NewPostgresStore(pg), audit.Options{
		RetentionDays: func() int { return appSettings.Get().Audit.RetentionDays },
		Logger:        logger,
	})
	go auditLog.Run(ctx)

	// Flow collection starts before the web server. A UDP port from
	// EDDYMETER_FLOW_ADDRS that is already in use stops startup with a
	// clear error; one from the settings is reported on the Settings page.
	knownPort := func(protocol uint8, port uint16) bool {
		_, ok := refs.IANA().Service(protocol, port)
		return ok
	}
	ingestPipeline, err := startPipeline(ctx, logger, cfg, pg, refs, knownPort,
		appSettings.Get().Collection)
	if err != nil {
		return err
	}
	defer ingestPipeline.stop()
	appSettings.AddApplier(ingestPipeline.applySettings)

	// Copy friendly names into ClickHouse dictionaries for queries, now that
	// every source is loaded. It stops before the pipeline, whose ClickHouse
	// connection it uses.
	chUser, chPassword, err := clickhouse.Credentials(cfg.ClickHouseURL)
	if err != nil {
		return err
	}
	nameSync := namesync.New(namesync.Options{
		Conn:     ingestPipeline.conn,
		Username: chUser,
		Password: chPassword,
		Sources:  namesync.ServiceSources(ingestPipeline.devices, ingestPipeline.interfaces, subnetLabels, refs),
		Logger:   logger,
	})
	nameSyncDone := make(chan struct{})
	go func() {
		defer close(nameSyncDone)
		nameSync.Run(ctx)
	}()
	defer func() {
		stop()
		<-nameSyncDone
	}()

	// Optional SNMP polling of interface names. Its credentials are
	// encrypted with the same key.
	snmpPoller := snmp.New(snmp.Options{
		Store: snmp.NewPostgresStore(pg), Box: box, Devices: ingestPipeline.devices,
		Interfaces: ingestPipeline.interfaces, Logger: logger,
	})
	snmpDone := make(chan struct{})
	go func() {
		defer close(snmpDone)
		snmpPoller.Run(ctx)
	}()
	defer func() {
		stop()
		<-snmpDone
	}()

	// Reports: the filter engine resolves names through these sources, and
	// the Explore service runs queries on its own ClickHouse connection.
	sources := explore.NewSources(explore.SourcesConfig{
		Devices: ingestPipeline.devices, Interfaces: ingestPipeline.interfaces, Labels: subnetLabels,
		ASNames: refs, IANA: refs.IANA,
	})
	engine := query.NewEngine(sources)
	reportConn, err := clickhouse.OpenConn(ctx, cfg.ClickHouseURL)
	if err != nil {
		return err
	}
	defer func() { _ = reportConn.Close() }()
	reports := explore.New(explore.Options{
		Conn: reportConn, Engine: engine, Sources: sources, IANA: refs.IANA,
		RetentionDays: func(context.Context) (int, error) {
			return appSettings.Get().Retention.FlowDays, nil
		},
		HourlyRetentionDays: func(context.Context) (int, error) {
			return appSettings.Get().Retention.HourlyDays, nil
		},
	})

	deviceHealth := health.New(health.Options{
		Devices: ingestPipeline.devices, Interfaces: ingestPipeline.interfaces, Conn: reportConn, Logger: logger,
		Labels: subnetLabels, Dismissals: health.NewPostgresDismissals(pg),
	})

	certs := tlscert.NewManager(tlscert.NewPostgresStore(pg, box), logger)
	if err := certs.Init(ctx); err != nil {
		return err
	}
	go certs.Run(ctx)

	// Configuration backups. A restore replaces the settings through
	// appSettings, which applies them; the components that cache the rest
	// load it again afterward.
	backups := backup.New(backup.Options{
		Pool: pg, Box: box, Settings: appSettings, Logger: logger,
		Reload: func(ctx context.Context) error {
			authn.ReloadTwoFactorPolicy()
			return errors.Join(
				ingestPipeline.devices.Load(ctx),
				ingestPipeline.interfaces.Load(ctx),
				subnetLabels.Load(ctx),
				certs.Reload(ctx),
				setupWizard.Load(ctx),
			)
		},
	})

	httpsListener, err := net.Listen("tcp", cfg.HTTPSAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPSAddr, err)
	}
	var httpListener net.Listener
	if cfg.HTTPAddr != "" {
		httpListener, err = net.Listen("tcp", cfg.HTTPAddr)
		if err != nil {
			_ = httpsListener.Close()
			return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
		}
	}

	checks := map[string]api.HealthCheck{
		"postgres":   pg.Ping,
		"clickhouse": ch.PingContext,
	}
	// Requests get their own base context, canceled only after the servers
	// have shut down, so in-flight requests can finish during a graceful
	// shutdown.
	requestCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	httpsServer := newServer(requestCtx, logger, api.NewHandler(logger, webui.Handler(), checks, authn,
		api.WithAudit(logger, auditLog),
		api.WithReferenceData(refs), api.WithSubnetLabels(logger, subnetLabels),
		api.WithSavedViews(logger, savedviews.NewService(savedviews.NewPostgresStore(pg), savedviews.Options{})),
		api.WithDevices(logger, ingestPipeline.devices, deviceHealth),
		api.WithExporterSetup(logger, ingestPipeline.collector.Addrs, ingestPipeline.SFlowPorts,
			ingestPipeline.ListenProblems),
		api.WithInterfaces(logger, ingestPipeline.interfaces, ingestPipeline.devices),
		api.WithSNMP(logger, snmpPoller),
		api.WithSettings(logger, appSettings, api.ServerInfo{
			HTTPSAddr:          cfg.HTTPSAddr,
			HTTPAddr:           cfg.HTTPAddr,
			FlowAddrsOverride:  ingestPipeline.ListenOverride(),
			FlowListening:      ingestPipeline.Listening,
			FlowListenProblems: ingestPipeline.ListenProblems,
			RetryFlowListen:    ingestPipeline.RetryListen,
			TestGeoCredentials: func(ctx context.Context, rd settings.ReferenceData) error {
				return refs.TestCredentials(ctx, geoConfig(rd))
			},
		}),
		api.WithTLSCertificate(logger, certs),
		api.WithBackup(logger, backups),
		api.WithSetupWizard(logger, setupWizard, &wizard.SystemChecker{
			PostgresVersion: func(ctx context.Context) (string, error) {
				var v string
				err := pg.QueryRow(ctx, "SHOW server_version").Scan(&v)
				return v, err
			},
			ClickHouseVersion: func(ctx context.Context) (string, error) {
				var v string
				err := ch.QueryRowContext(ctx, "SELECT version()").Scan(&v)
				return v, err
			},
			DataDir: cfg.DataDir,
		}),
		api.WithUpdates(updateChecker.Status),
		api.WithStorage(logger, storage.New(storage.Options{
			ClickHouse:   ch,
			PostgresSize: func(ctx context.Context) (uint64, error) { return postgres.DatabaseSize(ctx, pg) },
			Retention: func() storage.Retention {
				r := appSettings.Get().Retention
				return storage.Retention{FlowDays: r.FlowDays, HourlyDays: r.HourlyDays}
			},
			Logger: logger,
		}).Report),
		api.WithFilter(logger, engine), api.WithExplore(logger, engine, reports),
		api.WithExport(logger, api.ExportOptions{
			Engine: engine, Reports: reports, Records: api.ServiceRecords(reports),
			RawRowCap: func() int { return appSettings.Get().Export.RawRowCap },
			Location:  func() *time.Location { return appSettings.Get().Organization.Location() },
		})))
	httpsServer.TLSConfig = certs.TLSConfig()
	servers := []*http.Server{httpsServer}

	defer cancelRequests()
	serveErr := make(chan error, 2)
	go func() { serveErr <- httpsServer.ServeTLS(httpsListener, "", "") }()
	attrs := []any{slog.String("https", httpsListener.Addr().String())}
	if httpListener != nil {
		_, httpsPort, _ := net.SplitHostPort(httpsListener.Addr().String())
		httpServer := newServer(requestCtx, logger, api.RedirectToHTTPS(httpsPort))
		servers = append(servers, httpServer)
		go func() { serveErr <- httpServer.Serve(httpListener) }()
		attrs = append(attrs, slog.String("http_redirect", httpListener.Addr().String()))
	}
	logger.Info("eddymeter started", attrs...)

	var runErr error
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(shutdownCtx); err != nil && runErr == nil {
			runErr = fmt.Errorf("http shutdown: %w", err)
		}
	}
	return runErr
}

func newServer(ctx context.Context, logger *slog.Logger, handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          log.New(serverErrorLog{logger}, "", 0),
	}
}

// serverErrorLog sends http.Server's error log to slog. TLS handshake
// failures, which browsers cause routinely until the user accepts the
// self-signed certificate, are logged only at debug level.
type serverErrorLog struct{ logger *slog.Logger }

func (l serverErrorLog) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	level := slog.LevelWarn
	if strings.Contains(msg, "TLS handshake error") {
		level = slog.LevelDebug
	}
	l.logger.Log(context.Background(), level, msg)
	return len(p), nil
}

func openPostgres(ctx context.Context, logger *slog.Logger, url string) (*pgxpool.Pool, error) {
	var pool *pgxpool.Pool
	err := store.WaitFor(ctx, logger, "PostgreSQL", databaseWaitTimeout, func(ctx context.Context) error {
		var err error
		pool, err = postgres.Open(ctx, url)
		return err
	})
	if err != nil {
		return nil, err
	}

	applied, err := postgres.Migrate(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, err
	}
	logMigrations(logger, "PostgreSQL", applied)
	return pool, nil
}

func openClickHouse(ctx context.Context, logger *slog.Logger, url string) (*sql.DB, error) {
	var db *sql.DB
	err := store.WaitFor(ctx, logger, "ClickHouse", databaseWaitTimeout, func(ctx context.Context) error {
		var err error
		db, err = clickhouse.Open(ctx, url)
		return err
	})
	if err != nil {
		return nil, err
	}

	applied, err := clickhouse.Migrate(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	logMigrations(logger, "ClickHouse", applied)
	return db, nil
}

// completeExistingInstall marks the setup wizard as finished on an install
// that already had accounts before the wizard existed, so its admins are not
// sent through it again.
func completeExistingInstall(ctx context.Context, logger *slog.Logger, authn *auth.Service, setupWizard *wizard.Service) error {
	needed, err := authn.SetupNeeded(ctx)
	if err != nil {
		return err
	}
	done, err := setupWizard.CompleteExistingInstall(ctx, !needed)
	if err != nil {
		return err
	}
	if done {
		logger.Info("marked setup as completed for an existing install")
	}
	return nil
}

// applyFlowRetention sets the flows table TTL to keep raw flows for days.
func applyFlowRetention(ctx context.Context, logger *slog.Logger, ch *sql.DB, days int) error {
	if err := clickhouse.SetFlowRetention(ctx, ch, days); err != nil {
		return err
	}
	logger.Info("flow retention", slog.Int("days", days))
	return nil
}

// retentionApplier returns a settings.Applier that calls set when the flow
// retention changes.
func retentionApplier(set func(ctx context.Context, days int) error) settings.Applier {
	return func(ctx context.Context, old, next settings.Settings) error {
		if old.Retention.FlowDays == next.Retention.FlowDays {
			return nil
		}
		return set(ctx, next.Retention.FlowDays)
	}
}

// applyHourlyRetention sets the flows_hourly table TTL to keep hourly totals
// for days.
func applyHourlyRetention(ctx context.Context, logger *slog.Logger, ch *sql.DB, days int) error {
	if err := clickhouse.SetHourlyRetention(ctx, ch, days); err != nil {
		return err
	}
	logger.Info("hourly retention", slog.Int("days", days))
	return nil
}

// hourlyRetentionApplier returns a settings.Applier that calls set when the
// hourly retention changes.
func hourlyRetentionApplier(set func(ctx context.Context, days int) error) settings.Applier {
	return func(ctx context.Context, old, next settings.Settings) error {
		if old.Retention.HourlyDays == next.Retention.HourlyDays {
			return nil
		}
		return set(ctx, next.Retention.HourlyDays)
	}
}

func logMigrations(logger *slog.Logger, database string, applied []int64) {
	if len(applied) == 0 {
		logger.Info("database schema is up to date", slog.String("database", database))
		return
	}
	logger.Info("applied database migrations",
		slog.String("database", database),
		slog.Any("versions", applied),
	)
}

// geoConfig returns the reference data manager's view of the settings.
func geoConfig(rd settings.ReferenceData) refdata.GeoConfig {
	return refdata.GeoConfig{
		Source:            rd.GeoSource,
		MaxMindAccountID:  rd.MaxMindAccountID,
		MaxMindLicenseKey: rd.MaxMindLicenseKey,
		IPinfoToken:       rd.IPinfoToken,
		IP2LocationToken:  rd.IP2LocationToken,
	}
}
