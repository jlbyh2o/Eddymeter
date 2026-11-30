package refdata

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// maxDatabaseSize bounds a decompressed database download. DB-IP Lite files
// are about 10 MB.
const maxDatabaseSize = 256 << 20

// monthLayout formats a DB-IP release, which is named after its month.
const monthLayout = "2006-01"

// dbipDataset describes one DB-IP Lite database.
type dbipDataset struct {
	name string
	kind geoKind
	// file is the base name of DB-IP's download and of the stored file:
	// <file>-<YYYY-MM>.mmdb.gz is downloaded and <file>-<YYYY-MM>.mmdb is
	// stored.
	file string
}

var dbipDatasets = []dbipDataset{
	{name: DatasetASN, kind: kindASN, file: "dbip-asn-lite"},
	{name: DatasetCountry, kind: kindCountry, file: "dbip-country-lite"},
}

// errNotPublished means DB-IP has no file for the requested month.
var errNotPublished = errors.New("not published")

func (m *Manager) dbPointer(ds dbipDataset) *atomic.Pointer[geoDB] {
	if ds.kind == kindASN {
		return &m.asn
	}
	return &m.country
}

// loadedVersion returns the release month of the loaded database, or "".
func (m *Manager) loadedVersion(ds dbipDataset) string {
	if db := m.dbPointer(ds).Load(); db != nil {
		return db.version
	}
	return ""
}

// loadDBIPFile loads the newest stored release of a database, if any.
func (m *Manager) loadDBIPFile(ds dbipDataset) {
	version, path := m.newestStoredFile(ds)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path) //nolint:gosec // The path is built from the configured data directory.
	if err == nil {
		var db *geoDB
		db, err = openGeoDB(ds.kind, version, data)
		if err == nil {
			m.install(ds, db)
			m.logger.Info("loaded reference data", slog.String("dataset", ds.name), slog.String("version", version))
			return
		}
	}
	m.logger.Warn("could not load stored reference data; it will be downloaded again",
		slog.String("dataset", ds.name), slog.String("file", path), slog.Any("error", err))
}

// newestStoredFile finds the newest stored release of a database.
func (m *Manager) newestStoredFile(ds dbipDataset) (version, path string) {
	entries, err := os.ReadDir(m.opts.DataDir)
	if err != nil {
		return "", ""
	}
	for _, e := range entries {
		v, ok := storedVersion(ds, e.Name())
		if ok && e.Type().IsRegular() && v > version {
			version, path = v, filepath.Join(m.opts.DataDir, e.Name())
		}
	}
	return version, path
}

// storedVersion parses the release month out of a stored file name.
func storedVersion(ds dbipDataset, name string) (string, bool) {
	v, ok := strings.CutPrefix(name, ds.file+"-")
	if !ok {
		return "", false
	}
	v, ok = strings.CutSuffix(v, ".mmdb")
	if !ok {
		return "", false
	}
	if _, err := time.Parse(monthLayout, v); err != nil {
		return "", false
	}
	return v, true
}

func (m *Manager) install(ds dbipDataset, db *geoDB) {
	m.dbPointer(ds).Store(db)
	m.mu.Lock()
	st := m.status[ds.name]
	st.Loaded = true
	st.Version = db.version
	m.mu.Unlock()

	if ds.kind == kindASN {
		m.asnMu.Lock()
		close(m.asnChanged)
		m.asnChanged = make(chan struct{})
		m.asnMu.Unlock()
	}
}

// dbipDue reports whether a database should be downloaded now. DB-IP
// publishes a new release at the start of each month.
func (m *Manager) dbipDue(ds dbipDataset) bool {
	now := m.opts.Now().UTC()
	loaded := m.loadedVersion(ds)
	if loaded >= now.Format(monthLayout) {
		return false
	}
	st := m.statusOf(ds.name)
	if st.CheckedAt.IsZero() || (loaded == "" && !m.checkedSinceStart(ds.name)) {
		// Never checked, or nothing is loaded in this process yet: try now
		// rather than wait out a retry interval from before a restart,
		// which may have been made for this very reason.
		return true
	}
	wait := retryStale
	if loaded == "" {
		wait = retryMissing
	}
	return now.Sub(st.CheckedAt) >= wait
}

// refreshDBIP downloads this month's release of a database, or last month's
// if this month's is not published yet, unless that is already loaded.
func (m *Manager) refreshDBIP(ctx context.Context, ds dbipDataset) {
	now := m.opts.Now().UTC()
	thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	candidates := []string{thisMonth.Format(monthLayout), thisMonth.AddDate(0, -1, 0).Format(monthLayout)}
	loaded := m.loadedVersion(ds)
	m.mu.Lock()
	m.checked[ds.name] = true
	m.mu.Unlock()

	// err ends up nil on success, otherwise the most useful failure:
	// errNotPublished only if no release could be found at all.
	var err error
	for _, version := range candidates {
		if version <= loaded {
			break
		}
		e := m.downloadDBIP(ctx, ds, version)
		if e == nil {
			err = nil
			break
		}
		if err == nil || errors.Is(err, errNotPublished) {
			err = e
		}
		// Fall back to last month's release when this month's is not
		// published yet, or when nothing is loaded and this month's is
		// broken. A network failure would only fail again.
		if !errors.Is(e, errNotPublished) && (loaded != "" || classify(e) == StateOffline) {
			break
		}
	}
	if ctx.Err() != nil {
		return // Shutting down; this was not a real failure.
	}

	switch {
	case err == nil || (errors.Is(err, errNotPublished) && loaded != ""):
		// Updated, or the loaded release is still the newest one published.
		m.updateStatus(ctx, ds.name, func(st *Status) {
			st.State, st.Message, st.CheckedAt = StateOK, "", now
			if err == nil {
				st.UpdatedAt = now
			}
		})
	default:
		if errors.Is(err, errNotPublished) {
			err = fmt.Errorf("DB-IP has not published a database for %s or %s", candidates[0], candidates[1])
		}
		state := classify(err)
		m.logger.Warn("could not download reference data",
			slog.String("dataset", ds.name), slog.String("state", string(state)), slog.Any("error", err))
		m.updateStatus(ctx, ds.name, func(st *Status) {
			st.State, st.Message, st.CheckedAt = state, err.Error(), now
		})
	}
}

// downloadDBIP downloads, checks, stores, and installs one release.
func (m *Manager) downloadDBIP(ctx context.Context, ds dbipDataset, version string) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	url := fmt.Sprintf("%s/%s-%s.mmdb.gz", m.opts.DBIPURL, ds.file, version)
	start := time.Now()
	data, err := m.fetchGzip(ctx, url)
	if err != nil {
		return err
	}
	db, err := openGeoDB(ds.kind, version, data)
	if err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	m.install(ds, db)
	m.logger.Info("downloaded reference data",
		slog.String("dataset", ds.name), slog.String("version", version),
		slog.Int("bytes", len(data)), slog.Duration("duration", time.Since(start)))

	// The new data is in use even if it cannot be stored; it is then
	// downloaded again after a restart.
	name := fmt.Sprintf("%s-%s.mmdb", ds.file, version)
	if err := writeFileAtomic(m.opts.DataDir, name, data); err != nil {
		m.logger.Warn("could not store downloaded reference data",
			slog.String("dataset", ds.name), slog.Any("error", err))
		return nil
	}
	m.removeOldFiles(ds, version)
	return nil
}

// fetchGzip downloads a gzip-compressed file and returns it decompressed.
func (m *Manager) fetchGzip(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", m.userAgent)
	resp, err := m.opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNotPublished
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	data, err := io.ReadAll(io.LimitReader(gz, maxDatabaseSize+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if len(data) > maxDatabaseSize {
		return nil, fmt.Errorf("download %s: larger than %d bytes", url, maxDatabaseSize)
	}
	return data, nil
}

// removeTempFiles deletes temporary files that an interrupted write left
// in dir.
func removeTempFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// removeOldFiles deletes stored releases other than keep.
func (m *Manager) removeOldFiles(ds dbipDataset, keep string) {
	entries, err := os.ReadDir(m.opts.DataDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if v, ok := storedVersion(ds, e.Name()); ok && v != keep {
			_ = os.Remove(filepath.Join(m.opts.DataDir, e.Name()))
		}
	}
}

// classify tells a failure to reach the download server, which usually
// means there is no internet access, from other failures.
func classify(err error) State {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr), errors.As(err, &opErr):
		return StateOffline
	case errors.As(err, &netErr) && netErr.Timeout():
		return StateOffline
	default:
		return StateError
	}
}

// writeFileAtomic writes data to dir/name through a temporary file, so a
// crash never leaves a partly written file under the final name.
func writeFileAtomic(dir, name string, data []byte) (err error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}
