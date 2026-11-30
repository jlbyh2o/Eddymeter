// Package config loads the bootstrap settings Flowalyzer needs before it can
// reach its databases.
//
// Almost everything is configured in the web UI and stored in PostgreSQL.
// Only the settings required to start the process come from environment
// variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"strings"
)

// Environment variable names.
const (
	EnvHTTPAddr = "FLOWALYZER_HTTP_ADDR"
	EnvLogLevel = "FLOWALYZER_LOG_LEVEL"
)

// DefaultHTTPAddr is the address the web UI and API listen on when
// FLOWALYZER_HTTP_ADDR is not set.
const DefaultHTTPAddr = ":8080"

// Config holds the bootstrap settings.
type Config struct {
	// HTTPAddr is the host:port the web UI and API listen on.
	HTTPAddr string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
}

// Load reads the configuration using getenv, which is normally os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr: DefaultHTTPAddr,
		LogLevel: slog.LevelInfo,
	}

	if v := strings.TrimSpace(getenv(EnvHTTPAddr)); v != "" {
		if _, _, err := net.SplitHostPort(v); err != nil {
			return Config{}, fmt.Errorf("%s: %q is not a valid host:port address: %w", EnvHTTPAddr, v, err)
		}
		cfg.HTTPAddr = v
	}

	if v := strings.TrimSpace(getenv(EnvLogLevel)); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("%s: %q is not a valid level (use debug, info, warn, or error)", EnvLogLevel, v)
		}
	}

	return cfg, nil
}
