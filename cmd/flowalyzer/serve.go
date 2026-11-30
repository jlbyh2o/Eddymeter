package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/api"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/store"
	"github.com/jlbyh2o/Flowalyzer/internal/store/clickhouse"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
	"github.com/jlbyh2o/Flowalyzer/internal/version"
	"github.com/jlbyh2o/Flowalyzer/internal/webui"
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
	logger.Info("flowalyzer starting", slog.String("version", version.Version))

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

	if err := applyFlowRetention(ctx, logger, pg, ch); err != nil {
		// Not fatal: the flows table keeps its previous retention.
		logger.Error("could not apply the flow retention setting", slog.Any("error", err))
	}

	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	checks := map[string]api.HealthCheck{
		"postgres":   pg.Ping,
		"clickhouse": ch.PingContext,
	}
	server := &http.Server{
		Handler:           api.NewHandler(logger, webui.Handler(), checks),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	logger.Info("flowalyzer started", slog.String("http", listener.Addr().String()))

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("http shutdown: %w", err)
	}
	return nil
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

// applyFlowRetention sets the flows table TTL from the retention setting, or
// to the default if the setting has never been saved.
func applyFlowRetention(ctx context.Context, logger *slog.Logger, pg *pgxpool.Pool, ch *sql.DB) error {
	days := clickhouse.DefaultFlowRetentionDays
	if _, err := postgres.LoadSetting(ctx, pg, postgres.SettingFlowRetentionDays, &days); err != nil {
		return err
	}
	if err := clickhouse.SetFlowRetention(ctx, ch, days); err != nil {
		return err
	}
	logger.Info("flow retention", slog.Int("days", days))
	return nil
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
