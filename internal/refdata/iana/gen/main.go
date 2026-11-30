// Command gen downloads IANA's service-name and protocol-number registries
// and writes the reduced snapshot that package iana embeds.
//
// Run it with `go generate ./internal/refdata/iana` to refresh the snapshot.
package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

func main() {
	out := flag.String("out", "data", "directory to write the snapshot to")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	client := &http.Client{Timeout: time.Minute}
	snap, err := iana.Fetch(ctx, client, iana.ServicesURL, iana.ProtocolsURL, "Flowalyzer go generate")
	if err != nil {
		return err
	}
	files, err := snap.Files()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := os.WriteFile(filepath.Join(out, name), files[name], 0o600); err != nil {
			return err
		}
	}
	fmt.Printf("wrote IANA snapshot %s: %d service entries, %d protocols\n",
		snap.Version, len(snap.Services), len(snap.Protocols))
	return nil
}
