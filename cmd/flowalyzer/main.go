// Command flowalyzer runs the Flowalyzer service: the flow collector, the API,
// and the web UI.
//
// Usage:
//
//	flowalyzer [serve]               run the service (default)
//	flowalyzer init-secrets -dir D   generate database passwords in D if missing
//	flowalyzer healthcheck           exit 0 if the running service is healthy
//	flowalyzer version               print the version
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/jlbyh2o/Flowalyzer/internal/version"
)

func main() {
	args := os.Args[1:]
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}

	var err error
	switch command {
	case "serve":
		err = serve()
	case "init-secrets":
		err = initSecrets(args)
	case "healthcheck":
		err = healthcheck()
	case "version", "-version", "--version":
		fmt.Println(version.Version)
	default:
		fmt.Fprintf(os.Stderr, "flowalyzer: unknown command %q (use serve, init-secrets, healthcheck, or version)\n", command)
		os.Exit(2)
	}

	if err != nil {
		slog.Error("command failed", slog.String("command", command), slog.Any("error", err))
		os.Exit(1)
	}
}
