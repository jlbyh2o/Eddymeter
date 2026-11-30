// Package store holds helpers shared by the PostgreSQL and ClickHouse stores.
package store

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Attempt and backoff limits for WaitFor.
const (
	attemptTimeout = 5 * time.Second
	initialDelay   = 500 * time.Millisecond
	maxDelay       = 10 * time.Second
)

// WaitFor calls connect until it succeeds or timeout elapses, backing off
// between attempts. It is used at startup, when a database container may
// still be starting.
func WaitFor(ctx context.Context, logger *slog.Logger, name string, timeout time.Duration, connect func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	delay := initialDelay
	for attempt := 1; ; attempt++ {
		attemptCtx, cancelAttempt := context.WithTimeout(ctx, attemptTimeout)
		err := connect(attemptCtx)
		cancelAttempt()
		if err == nil {
			return nil
		}

		logger.Warn("waiting for database",
			slog.String("database", name),
			slog.Int("attempt", attempt),
			slog.Any("error", err),
		)

		select {
		case <-ctx.Done():
			return fmt.Errorf("%s is not reachable after %s: %w", name, timeout, err)
		case <-time.After(delay):
		}
		delay = min(delay*2, maxDelay)
	}
}
