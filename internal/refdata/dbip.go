package refdata

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// monthLayout formats a DB-IP release, which is named after its month.
const monthLayout = "2006-01"

// errNotPublished means DB-IP has no file for the requested month.
var errNotPublished = errors.New("not published")

// fetchDBIP downloads this month's release of a DB-IP Lite file, or last
// month's if this month's is not published yet, unless that is already
// loaded.
func fetchDBIP(ctx context.Context, m *Manager, _ GeoConfig, f geoFile, loaded string) (*geoDB, []byte, error) {
	now := m.opts.Now().UTC()
	thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	candidates := []string{thisMonth.Format(monthLayout), thisMonth.AddDate(0, -1, 0).Format(monthLayout)}

	// err ends up nil if nothing newer was looked for, otherwise the most
	// useful failure: errNotPublished only if no release could be found.
	var err error
	for _, version := range candidates {
		if version <= loaded {
			break
		}
		db, data, e := m.downloadDBIP(ctx, f, version)
		if e == nil {
			return db, data, nil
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
	switch {
	case err == nil || (errors.Is(err, errNotPublished) && loaded != ""):
		// The loaded release is still the newest one published.
		return nil, nil, errUpToDate
	case errors.Is(err, errNotPublished):
		return nil, nil, fmt.Errorf("DB-IP has not published a database for %s or %s", candidates[0], candidates[1])
	default:
		return nil, nil, err
	}
}

// downloadDBIP downloads and opens one release.
func (m *Manager) downloadDBIP(ctx context.Context, f geoFile, version string) (*geoDB, []byte, error) {
	url := fmt.Sprintf("%s/%s-%s.mmdb.gz", m.opts.DBIPURL, f.remote, version)
	data, err := m.fetchGzip(ctx, url)
	if err != nil {
		return nil, nil, err
	}
	db, err := openGeoDB(f.format, f.content, version, data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", url, err)
	}
	return db, data, nil
}
