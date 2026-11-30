package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/secrets"
)

// initSecrets generates database passwords for a Docker Compose install.
func initSecrets(args []string) error {
	flags := flag.NewFlagSet("init-secrets", flag.ContinueOnError)
	dir := flags.String("dir", "/secrets", "directory to write the password files to")
	if err := flags.Parse(args); err != nil {
		return err
	}

	created, err := secrets.Init(*dir)
	if err != nil {
		return err
	}
	if len(created) == 0 {
		fmt.Println("Database passwords already exist; nothing to do.")
		return nil
	}
	for _, name := range created {
		fmt.Printf("Generated %s\n", name)
	}
	return nil
}

// healthcheck queries the local service's health endpoint over HTTPS. It is
// used as the container health check, since the runtime image has no shell
// or curl.
func healthcheck() error {
	addr := os.Getenv(config.EnvHTTPSAddr)
	if addr == "" {
		addr = config.DefaultHTTPSAddr
	}
	url, err := healthURL(addr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The URL always points at this host; see healthURL.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // Loopback only.
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{
		// The certificate is usually self-signed, and the connection never
		// leaves this host, so it is not verified.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // Loopback only; see above.
	}}
	resp, err := client.Do(req) //nolint:gosec // Loopback only.
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// healthURL turns an HTTPS listen address into a URL on the loopback
// interface.
func healthURL(listenAddr string) (string, error) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", fmt.Errorf("invalid %s: %w", config.EnvHTTPSAddr, err)
	}
	if port == "" {
		return "", errors.New("listen address has no port")
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "https://" + net.JoinHostPort(host, port) + "/api/health", nil
}
