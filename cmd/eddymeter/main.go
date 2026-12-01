// Command eddymeter runs the Eddymeter service: the flow collector, the API,
// and the web UI.
//
// Usage:
//
//	eddymeter [serve]               run the service (default)
//	eddymeter init-secrets -dir D   generate database passwords in D if missing
//	eddymeter healthcheck           exit 0 if the running service is healthy
//	eddymeter admin COMMAND USER    reset a user's two-factor or password
//	eddymeter version               print the version
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jlbyh2o/Eddymeter/internal/version"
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
	case "admin":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runAdmin(ctx, args, os.Getenv, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	case "version", "-version", "--version":
		fmt.Println(version.Version)
	default:
		fmt.Fprintf(os.Stderr, "eddymeter: unknown command %q (use serve, init-secrets, healthcheck, admin, or version)\n", command)
		os.Exit(2)
	}

	if err != nil {
		slog.Error("command failed", slog.String("command", command), slog.Any("error", err))
		os.Exit(1)
	}
}
