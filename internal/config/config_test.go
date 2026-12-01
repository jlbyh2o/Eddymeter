package config

import (
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const (
	testPostgresURL   = "postgres://flowalyzer:secret@127.0.0.1:5432/flowalyzer?sslmode=disable"
	testClickHouseURL = "clickhouse://flowalyzer:secret@127.0.0.1:9000/flowalyzer"
)

// env returns a getenv function with the required database URLs set, plus
// any overrides. An override with an empty value unsets the variable.
func env(overrides map[string]string) func(string) string {
	vars := map[string]string{
		EnvPostgresURL:   testPostgresURL,
		EnvClickHouseURL: testClickHouseURL,
	}
	for k, v := range overrides {
		vars[k] = v
	}
	return func(key string) string { return vars[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPSAddr != DefaultHTTPSAddr {
		t.Errorf("HTTPSAddr = %q, want %q", cfg.HTTPSAddr, DefaultHTTPSAddr)
	}
	if cfg.HTTPAddr != DefaultHTTPAddr {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, DefaultHTTPAddr)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelInfo)
	}
	if cfg.PostgresURL != testPostgresURL {
		t.Errorf("PostgresURL = %q, want %q", cfg.PostgresURL, testPostgresURL)
	}
	if cfg.ClickHouseURL != testClickHouseURL {
		t.Errorf("ClickHouseURL = %q, want %q", cfg.ClickHouseURL, testClickHouseURL)
	}
	if cfg.DataDir != DefaultDataDir {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if cfg.FlowAddrs != nil {
		t.Errorf("FlowAddrs = %q, want nil", cfg.FlowAddrs)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		EnvHTTPSAddr: "127.0.0.1:9443",
		EnvHTTPAddr:  "127.0.0.1:9000",
		EnvLogLevel:  "debug",
		EnvDataDir:   " /srv/flowalyzer/data/ ",
		EnvFlowAddrs: " 127.0.0.1:2055, [::1]:4739 ,",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPSAddr != "127.0.0.1:9443" {
		t.Errorf("HTTPSAddr = %q, want %q", cfg.HTTPSAddr, "127.0.0.1:9443")
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, "127.0.0.1:9000")
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelDebug)
	}
	if cfg.DataDir != "/srv/flowalyzer/data" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/srv/flowalyzer/data")
	}
	if want := []string{"127.0.0.1:2055", "[::1]:4739"}; !slices.Equal(cfg.FlowAddrs, want) {
		t.Errorf("FlowAddrs = %q, want %q", cfg.FlowAddrs, want)
	}
}

func TestLoadDisablesHTTPRedirect(t *testing.T) {
	cfg, err := Load(env(map[string]string{EnvHTTPAddr: "off"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != "" {
		t.Errorf("HTTPAddr = %q, want empty", cfg.HTTPAddr)
	}
}

func TestLoadPasswordFiles(t *testing.T) {
	dir := t.TempDir()
	pgFile := filepath.Join(dir, "pg")
	chFile := filepath.Join(dir, "ch")
	if err := os.WriteFile(pgFile, []byte("pg-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chFile, []byte("ch-pass"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(env(map[string]string{
		EnvPostgresURL:            "postgres://flowalyzer@db:5432/flowalyzer",
		EnvPostgresPasswordFile:   pgFile,
		EnvClickHouseURL:          "clickhouse://flowalyzer:old@ch:9000/flowalyzer",
		EnvClickHousePasswordFile: chFile,
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	for name, tc := range map[string]struct{ raw, want string }{
		"postgres":   {cfg.PostgresURL, "pg-pass"},
		"clickhouse": {cfg.ClickHouseURL, "ch-pass"},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatalf("%s: parse %q: %v", name, tc.raw, err)
		}
		if got, _ := u.User.Password(); got != tc.want {
			t.Errorf("%s password = %q, want %q", name, got, tc.want)
		}
		if u.User.Username() != "flowalyzer" {
			t.Errorf("%s user = %q, want flowalyzer", name, u.User.Username())
		}
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	tests := map[string]map[string]string{
		"address without port":        {EnvHTTPAddr: "localhost"},
		"HTTPS address without port":  {EnvHTTPSAddr: "localhost:"},
		"same HTTP and HTTPS address": {EnvHTTPSAddr: ":9000", EnvHTTPAddr: ":9000"},
		"unknown log level":           {EnvLogLevel: "verbose"},
		"flow address without port":   {EnvFlowAddrs: ":2055,localhost"},
		"duplicate flow address":      {EnvFlowAddrs: ":2055,:2055"},
		"no flow addresses":           {EnvFlowAddrs: " , "},
		"missing postgres URL":        {EnvPostgresURL: ""},
		"missing clickhouse URL":      {EnvClickHouseURL: ""},
		"wrong postgres scheme":       {EnvPostgresURL: "mysql://u@h/db"},
		"wrong clickhouse scheme":     {EnvClickHouseURL: "http://u@h:8123/db"},
		"missing password file":       {EnvPostgresPasswordFile: filepath.Join(dir, "nope")},
		"empty password file":         {EnvClickHousePasswordFile: empty},
		"password file without user":  {EnvPostgresURL: "postgres://db:5432/flowalyzer", EnvPostgresPasswordFile: empty},
	}
	for name, vars := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(env(vars)); err == nil {
				t.Error("Load succeeded, want an error")
			}
		})
	}
}

func TestLoadPostgresURL(t *testing.T) {
	dir := t.TempDir()
	pgFile := filepath.Join(dir, "pg")
	if err := os.WriteFile(pgFile, []byte("pg-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Nothing but the PostgreSQL settings is needed, and other invalid
	// settings are ignored.
	vars := map[string]string{
		EnvPostgresURL:          "postgres://flowalyzer@db:5432/flowalyzer",
		EnvPostgresPasswordFile: pgFile,
		EnvFlowAddrs:            "not an address",
	}
	got, err := LoadPostgresURL(func(key string) string { return vars[key] })
	if err != nil {
		t.Fatalf("LoadPostgresURL: %v", err)
	}
	if got != "postgres://flowalyzer:pg-pass@db:5432/flowalyzer" {
		t.Errorf("LoadPostgresURL = %q", got)
	}

	if _, err := LoadPostgresURL(func(string) string { return "" }); err == nil {
		t.Error("LoadPostgresURL without a URL succeeded, want an error")
	}
}
