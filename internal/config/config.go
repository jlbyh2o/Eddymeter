// Package config loads the bootstrap settings Flowalyzer needs before it can
// reach its databases.
//
// Almost everything is configured in the web UI and stored in PostgreSQL.
// Only the settings required to start the process come from environment
// variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Environment variable names.
//
//nolint:gosec // These are variable names, not credentials.
const (
	EnvHTTPSAddr              = "FLOWALYZER_HTTPS_ADDR"
	EnvHTTPAddr               = "FLOWALYZER_HTTP_ADDR"
	EnvLogLevel               = "FLOWALYZER_LOG_LEVEL"
	EnvPostgresURL            = "FLOWALYZER_POSTGRES_URL"
	EnvPostgresPasswordFile   = "FLOWALYZER_POSTGRES_PASSWORD_FILE"
	EnvClickHouseURL          = "FLOWALYZER_CLICKHOUSE_URL"
	EnvClickHousePasswordFile = "FLOWALYZER_CLICKHOUSE_PASSWORD_FILE"
	EnvDataDir                = "FLOWALYZER_DATA_DIR"
	EnvFlowAddrs              = "FLOWALYZER_FLOW_ADDRS"
)

// Default listen addresses. The web UI and API are served over HTTPS; the
// plain HTTP listener only redirects to HTTPS. Both use unprivileged ports so
// the service can run as a non-root user.
const (
	DefaultHTTPSAddr = ":8443"
	DefaultHTTPAddr  = ":8080"
)

// DefaultFlowAddrs are the UDP addresses that receive NetFlow and IPFIX
// until an admin changes them in the settings: port 2055, the usual NetFlow
// port and MikroTik's default, and 4739, the IANA port for IPFIX.
// DefaultSFlowAddrs, with the IANA sFlow port 6343, receive sFlow. Every
// flow listener accepts NetFlow v5, v9, IPFIX, and sFlow v5; the lists are
// separate so each protocol gets its standard port.
var (
	DefaultFlowAddrs  = []string{":2055", ":4739"}
	DefaultSFlowAddrs = []string{":6343"}
)

// Disabled is the value that turns off the plain HTTP redirect listener.
const Disabled = "off"

// DefaultDataDir is where downloaded reference data is stored when
// FLOWALYZER_DATA_DIR is not set. The container image provides it as a
// volume.
const DefaultDataDir = "/var/lib/flowalyzer"

// Config holds the bootstrap settings.
type Config struct {
	// HTTPSAddr is the host:port the web UI and API listen on, over HTTPS.
	HTTPSAddr string
	// HTTPAddr is the host:port of the plain HTTP listener, which redirects
	// to HTTPS. It is empty when the listener is disabled.
	HTTPAddr string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
	// PostgresURL is the PostgreSQL connection URL, including the password.
	PostgresURL string
	// ClickHouseURL is the ClickHouse connection URL, including the password.
	ClickHouseURL string
	// DataDir is the directory for downloaded reference data, such as the
	// AS and country databases.
	DataDir string
	// FlowAddrs are the UDP host:port addresses that receive flows, from
	// FLOWALYZER_FLOW_ADDRS. When set, they override both the NetFlow/IPFIX
	// and the sFlow listen addresses in the settings; when the variable is
	// not set, it is empty and the settings apply.
	FlowAddrs []string
}

// Load reads the configuration using getenv, which is normally os.Getenv.
//
// A database password can be supplied in the URL itself or, preferably, in a
// file named by the matching *_PASSWORD_FILE variable. A password file
// overrides any password in the URL.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPSAddr: DefaultHTTPSAddr,
		HTTPAddr:  DefaultHTTPAddr,
		LogLevel:  slog.LevelInfo,
		DataDir:   DefaultDataDir,
	}

	if v := strings.TrimSpace(getenv(EnvHTTPSAddr)); v != "" {
		if err := validateAddr(v); err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvHTTPSAddr, err)
		}
		cfg.HTTPSAddr = v
	}
	if v := strings.TrimSpace(getenv(EnvHTTPAddr)); strings.EqualFold(v, Disabled) {
		cfg.HTTPAddr = ""
	} else if v != "" {
		if err := validateAddr(v); err != nil {
			return Config{}, fmt.Errorf("%s: %w (use host:port, or %q to disable)", EnvHTTPAddr, err, Disabled)
		}
		cfg.HTTPAddr = v
	}
	if cfg.HTTPAddr != "" && cfg.HTTPAddr == cfg.HTTPSAddr {
		return Config{}, fmt.Errorf("%s and %s must be different addresses", EnvHTTPSAddr, EnvHTTPAddr)
	}

	if v := strings.TrimSpace(getenv(EnvLogLevel)); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("%s: %q is not a valid level (use debug, info, warn, or error)", EnvLogLevel, v)
		}
	}

	if v := strings.TrimSpace(getenv(EnvDataDir)); v != "" {
		cfg.DataDir = filepath.Clean(v)
	}

	if v := strings.TrimSpace(getenv(EnvFlowAddrs)); v != "" {
		addrs, err := flowAddrs(v)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvFlowAddrs, err)
		}
		cfg.FlowAddrs = addrs
	}

	var err error
	cfg.PostgresURL, err = LoadPostgresURL(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.ClickHouseURL, err = databaseURL(getenv, EnvClickHouseURL, EnvClickHousePasswordFile, "clickhouse")
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// LoadPostgresURL reads only the PostgreSQL connection URL, merging in the
// password file the same way Load does. Tools that need nothing else, such
// as the admin commands, use it so unrelated settings can't stop them.
func LoadPostgresURL(getenv func(string) string) (string, error) {
	return databaseURL(getenv, EnvPostgresURL, EnvPostgresPasswordFile, "postgres", "postgresql")
}

// validateAddr checks a host:port listen address.
func validateAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%q is not a valid host:port address: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("%q has no port", addr)
	}
	return nil
}

// flowAddrs parses a comma-separated list of UDP listen addresses.
func flowAddrs(list string) ([]string, error) {
	var addrs []string
	for a := range strings.SplitSeq(list, ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if err := validateAddr(a); err != nil {
			return nil, err
		}
		if slices.Contains(addrs, a) {
			return nil, fmt.Errorf("%q is listed twice", a)
		}
		addrs = append(addrs, a)
	}
	if len(addrs) == 0 {
		return nil, errors.New("no addresses given")
	}
	return addrs, nil
}

// databaseURL reads a required database URL and merges in the password from
// the optional password file.
func databaseURL(getenv func(string) string, urlVar, passwordFileVar string, schemes ...string) (string, error) {
	raw := strings.TrimSpace(getenv(urlVar))
	if raw == "" {
		return "", fmt.Errorf("%s is required", urlVar)
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%s is not a valid URL", urlVar)
	}
	if !validScheme(u.Scheme, schemes) {
		return "", fmt.Errorf("%s must use the %s:// scheme", urlVar, schemes[0])
	}

	path := strings.TrimSpace(getenv(passwordFileVar))
	if path == "" {
		return raw, nil
	}
	password, err := readPasswordFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", passwordFileVar, err)
	}
	username := ""
	if u.User != nil {
		username = u.User.Username()
	}
	if username == "" {
		return "", fmt.Errorf("%s must include a user name when %s is set", urlVar, passwordFileVar)
	}
	u.User = url.UserPassword(username, password)
	return u.String(), nil
}

func validScheme(scheme string, allowed []string) bool {
	for _, s := range allowed {
		if strings.EqualFold(scheme, s) {
			return true
		}
	}
	return false
}

func readPasswordFile(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // The path comes from the operator's configuration.
	if err != nil {
		return "", fmt.Errorf("read password file: %w", err)
	}
	password := strings.TrimRight(string(data), "\r\n")
	if password == "" {
		return "", errors.New("password file is empty")
	}
	return password, nil
}
