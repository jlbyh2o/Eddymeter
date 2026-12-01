package refdata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// GeoConfig returns the configured AS and country data source.
func (m *Manager) GeoConfig() GeoConfig {
	m.geoMu.Lock()
	defer m.geoMu.Unlock()
	return m.geo
}

// takeGeoConfig returns the configured source and whether it changed since
// the last call.
func (m *Manager) takeGeoConfig() (GeoConfig, bool) {
	m.geoMu.Lock()
	defer m.geoMu.Unlock()
	changed := m.geoChanged
	m.geoChanged = false
	return m.geo, changed
}

// SetGeoConfig changes the AS and country data source or its credentials.
// If the source or its credentials changed, its data is downloaded at once
// in the background, by Run. The data in use stays in use until all of the
// new source's data has downloaded, and replaces it then; if a download
// fails, the status says why and it is tried again later.
func (m *Manager) SetGeoConfig(cfg GeoConfig) {
	cfg = cfg.selected()
	m.geoMu.Lock()
	changed := cfg != m.geo
	m.geo = cfg
	m.geoChanged = m.geoChanged || changed
	m.geoMu.Unlock()
	if !changed {
		return
	}
	m.labelUnloaded()
	m.wake(false)
}

// selected returns the configuration with a known source and only that
// source's credentials, so other sources' credentials don't count as a
// change.
func (cfg GeoConfig) selected() GeoConfig {
	out := GeoConfig{Source: sourceByID(cfg.Source).id}
	switch out.Source {
	case SourceMaxMind:
		out.MaxMindAccountID, out.MaxMindLicenseKey = cfg.MaxMindAccountID, cfg.MaxMindLicenseKey
	case SourceIPinfo:
		out.IPinfoToken = cfg.IPinfoToken
	case SourceIP2Location:
		out.IP2LocationToken = cfg.IP2LocationToken
	}
	return out
}

// labelUnloaded sets the source shown for AS and country datasets that are
// not loaded to the configured source.
func (m *Manager) labelUnloaded() {
	src := sourceByID(m.GeoConfig().Source)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range []string{DatasetASN, DatasetCountry} {
		if st := m.status[name]; !st.Loaded {
			st.Source, st.SourceID = src.name, src.id
		}
	}
}

func (m *Manager) dbFor(dataset string) *atomic.Pointer[geoDB] {
	if dataset == DatasetASN {
		return &m.asn
	}
	return &m.country
}

// loadedFrom returns the version of f in use, or "" unless every dataset
// f provides is loaded from it.
func (m *Manager) loadedFrom(f geoFile) string {
	version := ""
	for _, name := range f.datasets() {
		db := m.dbFor(name).Load()
		if db == nil || db.file != f.prefix {
			return ""
		}
		version = db.version
	}
	return version
}

// otherSourceInUse returns the name of a source other than src whose AS or
// country data is in use, if any.
func (m *Manager) otherSourceInUse(src *geoSource) (string, bool) {
	for _, name := range []string{DatasetASN, DatasetCountry} {
		if db := m.dbFor(name).Load(); db != nil && db.source != src.id {
			return sourceByID(db.source).name, true
		}
	}
	return "", false
}

// install puts db in use for the given datasets, which f provides.
func (m *Manager) install(src *geoSource, f geoFile, db *geoDB, datasets []string) {
	db.source, db.file = src.id, f.prefix
	for _, name := range datasets {
		m.dbFor(name).Store(db)
		m.mu.Lock()
		st := m.status[name]
		st.Loaded = true
		st.Version = db.version
		st.Source, st.SourceID = src.name, src.id
		m.mu.Unlock()

		if name == DatasetASN {
			m.asnMu.Lock()
			close(m.asnChanged)
			m.asnChanged = make(chan struct{})
			m.asnMu.Unlock()
		}
	}
}

// loadGeoFiles loads the newest stored release of each file of the
// configured source. Datasets it has no stored data for use another
// source's stored data, if any, until the configured source downloads, as
// after a switch whose download failed.
func (m *Manager) loadGeoFiles() {
	src := sourceByID(m.GeoConfig().Source)
	for _, f := range src.files {
		m.loadStoredFile(src, f, f.datasets())
	}
	for _, other := range geoSources {
		if other == src {
			continue
		}
		for _, f := range other.files {
			var missing []string
			for _, name := range f.datasets() {
				if m.dbFor(name).Load() == nil {
					missing = append(missing, name)
				}
			}
			if len(missing) > 0 {
				m.loadStoredFile(other, f, missing)
			}
		}
	}
	m.labelUnloaded()
}

// loadStoredFile loads the newest stored release of f, if any, for the
// given datasets.
func (m *Manager) loadStoredFile(src *geoSource, f geoFile, datasets []string) {
	version, path := m.newestStoredFile(src, f)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path) //nolint:gosec // The path is built from the configured data directory.
	if err == nil {
		var db *geoDB
		db, err = openGeoDB(f.format, f.content, version, data)
		if err == nil {
			m.install(src, f, db, datasets)
			m.logger.Info("loaded reference data", slog.String("file", f.prefix), slog.String("version", version))
			return
		}
	}
	m.logger.Warn("could not load stored reference data; it will be downloaded again",
		slog.String("file", path), slog.Any("error", err))
}

// newestStoredFile finds the newest stored release of f.
func (m *Manager) newestStoredFile(src *geoSource, f geoFile) (version, path string) {
	entries, err := os.ReadDir(m.opts.DataDir)
	if err != nil {
		return "", ""
	}
	for _, e := range entries {
		v, ok := storedVersion(src, f, e.Name())
		if ok && e.Type().IsRegular() && v > version {
			version, path = v, filepath.Join(m.opts.DataDir, e.Name())
		}
	}
	return version, path
}

// storedFileName returns the name a release of f is stored under.
func storedFileName(f geoFile, version string) string {
	return f.prefix + "-" + version + ".mmdb"
}

// storedVersion parses the version out of the name of a stored release of
// f.
func storedVersion(src *geoSource, f geoFile, name string) (string, bool) {
	v, ok := strings.CutPrefix(name, f.prefix+"-")
	if !ok {
		return "", false
	}
	v, ok = strings.CutSuffix(v, ".mmdb")
	if !ok {
		return "", false
	}
	if _, err := time.Parse(src.versionLayout, v); err != nil {
		return "", false
	}
	return v, true
}

// storeFile saves a downloaded release of f and deletes older ones. The new
// data is in use even if it cannot be stored; it is then downloaded again
// after a restart.
func (m *Manager) storeFile(src *geoSource, f geoFile, version string, data []byte) {
	if err := writeFileAtomic(m.opts.DataDir, storedFileName(f, version), data); err != nil {
		m.logger.Warn("could not store downloaded reference data",
			slog.String("file", f.prefix), slog.Any("error", err))
		return
	}
	m.removeStoredFiles(func(other *geoSource, of geoFile, v string) bool {
		return other == src && of.prefix == f.prefix && v != version
	})
}

// removeStoredFiles deletes the stored releases that match.
func (m *Manager) removeStoredFiles(match func(src *geoSource, f geoFile, version string) bool) {
	entries, err := os.ReadDir(m.opts.DataDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		for _, src := range geoSources {
			for _, f := range src.files {
				if v, ok := storedVersion(src, f, e.Name()); ok && match(src, f, v) {
					_ = os.Remove(filepath.Join(m.opts.DataDir, e.Name()))
				}
			}
		}
	}
}

// geoFileDue reports whether f of the configured source src should be
// checked for a newer release now.
func (m *Manager) geoFileDue(src *geoSource, f geoFile) bool {
	now := m.opts.Now()
	loaded := m.loadedFrom(f)
	if loaded != "" && src.current != nil && src.current(now, loaded) {
		return false
	}
	if m.releaseChecked(src, f) {
		return false
	}
	st := m.statusOf(f.datasets()[0])
	if st.CheckedAt.IsZero() || (loaded == "" && !m.checkedSinceStart(f.prefix)) {
		// Never checked, or not loaded in this process yet: try now rather
		// than wait out a retry interval from before a restart, which may
		// have been made for this very reason.
		return true
	}
	var wait time.Duration
	switch {
	case st.State == StateRejected:
		// Repeated requests with bad credentials can get the server's
		// address rate-limited.
		wait = retryStale
	case loaded == "":
		wait = retryMissing
	case st.State == StateOK:
		wait = src.refresh
	default:
		wait = retryStale
	}
	if src.released != nil {
		// Every check is a download, and the source allows few.
		wait = max(wait, retryStale)
	}
	return now.Sub(st.CheckedAt) >= wait
}

// releaseChecked reports whether f of src, a source that publishes on known
// days, has its newest release loaded or was checked since that release
// came out, so a check now would download the same data again.
func (m *Manager) releaseChecked(src *geoSource, f geoFile) bool {
	if src.released == nil {
		return false
	}
	loaded := m.loadedFrom(f)
	if loaded == "" {
		return false
	}
	released := src.released(m.opts.Now())
	if loaded >= released.Add(-releaseBuildSlack).Format(time.DateOnly) {
		return true
	}
	st := m.statusOf(f.datasets()[0])
	return st.State == StateOK && !st.CheckedAt.Before(released)
}

// fetched is the outcome of checking one file for a newer release.
type fetched struct {
	f    geoFile
	db   *geoDB
	data []byte
	err  error
}

// fetchFile checks f of src for a release newer than the one in use or
// staged. A staged release that is still the newest is returned as if it
// had just downloaded, so a switch that failed for another file doesn't
// download this one again.
func (m *Manager) fetchFile(ctx context.Context, src *geoSource, cfg GeoConfig, f geoFile) fetched {
	loaded := m.loadedFrom(f)
	m.mu.Lock()
	staged, isStaged := m.staged[f.prefix]
	m.mu.Unlock()
	if isStaged && loaded == "" {
		loaded = staged.db.version
	}
	start := time.Now()
	db, data, err := src.fetch(ctx, m, cfg, f, loaded)
	switch {
	case err == nil:
		m.logger.Info("downloaded reference data",
			slog.String("source", src.id), slog.String("file", f.prefix), slog.String("version", db.version),
			slog.Int("bytes", len(data)), slog.Duration("duration", time.Since(start)))
	case isStaged && loaded == staged.db.version && errors.Is(err, errUpToDate):
		return staged
	}
	return fetched{f: f, db: db, data: data, err: err}
}

// stage keeps a downloaded release that can't be installed yet.
func (m *Manager) stage(r fetched) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.staged[r.f.prefix] = r
}

// unstage forgets staged releases of f, or with an empty prefix, all.
func (m *Manager) unstage(prefix string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if prefix == "" {
		clear(m.staged)
		return
	}
	delete(m.staged, prefix)
}

// refreshGeo checks the configured source's files that are due, or with
// force or after a configuration change all of them, for newer releases,
// and installs what it downloads. With force alone, files whose newest
// release is known to be in use are skipped if checking means downloading.
//
// While another source's data is in use, every file of the configured
// source is downloaded, and the new data replaces the old only if all of it
// downloaded. Otherwise the old data stays in use, and the status says why.
func (m *Manager) refreshGeo(ctx context.Context, force bool) {
	cfg, changed := m.takeGeoConfig()
	src := sourceByID(cfg.Source)
	now := m.opts.Now().UTC()
	otherName, replacing := m.otherSourceInUse(src)

	var files []geoFile
	for _, f := range src.files {
		// A forced check skips files whose newest release is known to be
		// in use, when checking would download it again.
		if changed || (force && !m.releaseChecked(src, f)) || m.geoFileDue(src, f) {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return
	}
	if replacing {
		files = src.files
	}

	results := make([]fetched, 0, len(files))
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.checked[f.prefix] = true
		m.mu.Unlock()
		results = append(results, m.fetchFile(ctx, src, cfg, f))
	}
	if ctx.Err() != nil {
		return // Shutting down; this was not a real failure.
	}
	if m.GeoConfig() != cfg {
		return // Changed meanwhile; the next check uses the new settings.
	}

	var failure error
	for _, r := range results {
		if r.err != nil && !errors.Is(r.err, errUpToDate) {
			failure = r.err
			break
		}
	}
	hold := replacing && failure != nil
	for _, r := range results {
		switch {
		case hold:
			err := r.err
			if err == nil || errors.Is(err, errUpToDate) {
				err = failure
			}
			if r.err == nil {
				// Keep it for the retry, which then downloads only the
				// files that failed: MaxMind limits daily downloads.
				m.stage(r)
			}
			state := classify(err)
			msg := fmt.Sprintf("%v. The %s data stays in use until %s downloads.", err, otherName, src.name)
			m.logger.Warn("could not switch reference data source",
				slog.String("source", src.id), slog.String("file", r.f.prefix),
				slog.String("state", string(state)), slog.Any("error", err))
			m.updateGeoStatus(ctx, r.f, func(st *Status) {
				st.State, st.Message, st.CheckedAt = state, msg, now
			})
		case r.err == nil:
			m.unstage(r.f.prefix)
			m.install(src, r.f, r.db, r.f.datasets())
			m.storeFile(src, r.f, r.db.version, r.data)
			m.updateGeoStatus(ctx, r.f, func(st *Status) {
				st.State, st.Message, st.CheckedAt, st.UpdatedAt = StateOK, "", now, now
			})
		case errors.Is(r.err, errUpToDate):
			m.updateGeoStatus(ctx, r.f, func(st *Status) {
				st.State, st.Message, st.CheckedAt = StateOK, "", now
			})
		default:
			state := classify(r.err)
			m.logger.Warn("could not download reference data",
				slog.String("source", src.id), slog.String("file", r.f.prefix),
				slog.String("state", string(state)), slog.Any("error", r.err))
			m.updateGeoStatus(ctx, r.f, func(st *Status) {
				st.State, st.Message, st.CheckedAt = state, r.err.Error(), now
			})
		}
	}

	if _, other := m.otherSourceInUse(src); !other && m.asn.Load() != nil && m.country.Load() != nil {
		// Any switch is complete. Other sources' files would only be used
		// after a restart, and MaxMind's license requires deleting
		// outdated GeoLite data.
		m.removeStoredFiles(func(s *geoSource, _ geoFile, _ string) bool { return s != src })
		m.unstage("")
	}
}

// updateGeoStatus changes the status of every dataset f provides.
func (m *Manager) updateGeoStatus(ctx context.Context, f geoFile, update func(*Status)) {
	for _, name := range f.datasets() {
		m.updateStatus(ctx, name, update)
	}
}
