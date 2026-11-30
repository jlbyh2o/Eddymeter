package refdata

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// ianaDir is the subdirectory of the data directory that holds downloaded
// IANA registries.
const ianaDir = "iana"

// loadIANAFiles loads downloaded registries if they are newer than the
// built-in snapshot.
func (m *Manager) loadIANAFiles() {
	dir := filepath.Join(m.opts.DataDir, ianaDir)
	if _, err := os.Stat(dir); err != nil {
		return
	}
	reg, err := iana.Load(os.DirFS(dir))
	if err != nil {
		m.logger.Warn("could not load stored IANA registries; using the built-in copy", slog.Any("error", err))
		return
	}
	if reg.Version() > m.IANA().Version() {
		m.installIANA(reg)
	}
}

func (m *Manager) installIANA(reg *iana.Registry) {
	m.iana.Store(reg)
	m.mu.Lock()
	m.status[DatasetIANA].Version = reg.Version()
	m.mu.Unlock()
}

// ianaDue reports whether the IANA registries should be downloaded now.
// They change rarely, so they are refreshed monthly.
func (m *Manager) ianaDue() bool {
	st := m.statusOf(DatasetIANA)
	if st.CheckedAt.IsZero() {
		return true
	}
	wait := ianaRefresh
	if st.State != StateOK {
		wait = retryStale
	}
	return m.opts.Now().Sub(st.CheckedAt) >= wait
}

// refreshIANA downloads the IANA registries and installs them if they are
// newer than the loaded copy. A failure is harmless: the loaded copy, at
// worst the built-in one, stays in use.
func (m *Manager) refreshIANA(ctx context.Context) {
	now := m.opts.Now().UTC()
	changed, err := m.downloadIANA(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		state := classify(err)
		m.logger.Warn("could not download IANA registries; using the loaded copy",
			slog.String("state", string(state)), slog.Any("error", err))
		m.updateStatus(ctx, DatasetIANA, func(st *Status) {
			st.State, st.Message, st.CheckedAt = state, err.Error(), now
		})
		return
	}
	m.updateStatus(ctx, DatasetIANA, func(st *Status) {
		st.State, st.Message, st.CheckedAt = StateOK, "", now
		if changed {
			st.UpdatedAt = now
		}
	})
}

func (m *Manager) downloadIANA(ctx context.Context) (changed bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	snap, err := iana.Fetch(ctx, m.opts.Client, m.opts.IANAServicesURL, m.opts.IANAProtocolsURL, m.userAgent)
	if err != nil {
		return false, err
	}
	if snap.Version <= m.IANA().Version() {
		return false, nil
	}
	m.installIANA(snap.Registry())
	m.logger.Info("downloaded IANA registries", slog.String("version", snap.Version))

	files, err := snap.Files()
	if err != nil {
		return true, err
	}
	dir := filepath.Join(m.opts.DataDir, ianaDir)
	// Write the version last, so an interrupted update never labels old
	// files with a new version.
	names := slices.Sorted(maps.Keys(files))
	names = append(slices.DeleteFunc(names, func(n string) bool { return n == iana.VersionFile }), iana.VersionFile)
	for _, name := range names {
		if err := writeFileAtomic(dir, name, files[name]); err != nil {
			m.logger.Warn("could not store downloaded IANA registries", slog.Any("error", err))
			return true, nil
		}
	}
	return true, nil
}
