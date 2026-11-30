package iana

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Download locations of IANA's registries in CSV format.
const (
	ServicesURL  = "https://www.iana.org/assignments/service-names-port-numbers/service-names-port-numbers.csv"
	ProtocolsURL = "https://www.iana.org/assignments/protocol-numbers/protocol-numbers-1.csv"
)

// maxDownloadSize bounds each registry download. The service registry is
// about 1 MB.
const maxDownloadSize = 64 << 20

// Snapshot is a parsed copy of both registries.
type Snapshot struct {
	// Version is the date IANA last changed either registry (YYYY-MM-DD).
	Version   string
	Services  []ServiceEntry
	Protocols []Protocol
}

// Registry builds a registry from the snapshot.
func (s *Snapshot) Registry() *Registry {
	return New(s.Version, s.Services, s.Protocols)
}

// Files returns the snapshot's file contents keyed by file name (ServicesFile,
// ProtocolsFile, and VersionFile), in the reduced format that Load reads.
func (s *Snapshot) Files() (map[string][]byte, error) {
	var services, protocols bytes.Buffer
	if err := WriteServices(&services, s.Services); err != nil {
		return nil, err
	}
	if err := WriteProtocols(&protocols, s.Protocols); err != nil {
		return nil, err
	}
	return map[string][]byte{
		ServicesFile:  services.Bytes(),
		ProtocolsFile: protocols.Bytes(),
		VersionFile:   []byte(s.Version + "\n"),
	}, nil
}

// Fetch downloads and parses both registries. userAgent is sent with each
// request.
func Fetch(ctx context.Context, client *http.Client, servicesURL, protocolsURL, userAgent string) (*Snapshot, error) {
	servicesData, servicesModified, err := download(ctx, client, servicesURL, userAgent)
	if err != nil {
		return nil, err
	}
	protocolsData, protocolsModified, err := download(ctx, client, protocolsURL, userAgent)
	if err != nil {
		return nil, err
	}
	services, err := ParseServices(bytes.NewReader(servicesData))
	if err != nil {
		return nil, err
	}
	protocols, err := ParseProtocols(bytes.NewReader(protocolsData))
	if err != nil {
		return nil, err
	}

	modified := servicesModified
	if protocolsModified.After(modified) {
		modified = protocolsModified
	}
	if modified.IsZero() {
		modified = time.Now()
	}
	return &Snapshot{
		Version:   modified.UTC().Format(time.DateOnly),
		Services:  services,
		Protocols: protocols,
	}, nil
}

func download(ctx context.Context, client *http.Client, url, userAgent string) ([]byte, time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadSize+1))
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("download %s: %w", url, err)
	}
	if len(data) > maxDownloadSize {
		return nil, time.Time{}, fmt.Errorf("download %s: larger than %d bytes", url, maxDownloadSize)
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return data, modified, nil
}
