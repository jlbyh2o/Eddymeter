package refdata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// DefaultIPinfoURL is where IPinfo publishes its free Lite database, one
// uncompressed MMDB file with the AS and country of each network. The
// access token is passed as the "token" query parameter.
const DefaultIPinfoURL = "https://ipinfo.io/data/ipinfo_lite.mmdb"

// ipinfoRequest returns a request for the IPinfo Lite database.
func (m *Manager) ipinfoRequest(cfg GeoConfig) (request, error) {
	if cfg.IPinfoToken == "" {
		return request{}, rejected(errors.New("enter an IPinfo access token"))
	}
	u, err := url.Parse(m.opts.IPinfoURL)
	if err != nil {
		return request{}, fmt.Errorf("invalid IPinfo URL: %w", err)
	}
	shown := u.String()
	q := u.Query()
	q.Set("token", cfg.IPinfoToken)
	u.RawQuery = q.Encode()
	return request{method: http.MethodGet, url: u.String(), shown: shown, secret: cfg.IPinfoToken}, nil
}

// fetchIPinfo downloads the IPinfo Lite database. Its version is the day
// it was built, from its metadata.
func fetchIPinfo(ctx context.Context, m *Manager, cfg GeoConfig, f geoFile, loaded string) (*geoDB, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := m.ipinfoRequest(cfg)
	if err != nil {
		return nil, nil, err
	}
	resp, err := m.do(ctx, req)
	if err != nil {
		return nil, nil, ipinfoError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := readLimited(resp.Body, req.shown)
	if err != nil {
		return nil, nil, err
	}
	db, err := openGeoDB(f.format, f.content, "", data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", req.shown, err)
	}
	db.version = db.buildDate()
	if db.version == "" {
		return nil, nil, fmt.Errorf("%s: the database has no build date", req.shown)
	}
	if db.version <= loaded {
		return nil, nil, errUpToDate
	}
	return db, data, nil
}

// testIPinfo checks the token by asking for the first byte of the database.
func testIPinfo(ctx context.Context, m *Manager, cfg GeoConfig) error {
	req, err := m.ipinfoRequest(cfg)
	if err != nil {
		return err
	}
	req.prepare = func(r *http.Request) { r.Header.Set("Range", "bytes=0-0") }
	resp, err := m.do(ctx, req)
	if err != nil {
		return ipinfoError(err)
	}
	return resp.Body.Close()
}

// ipinfoError explains IPinfo's error statuses.
func ipinfoError(err error) error {
	var se *statusError
	if errors.As(err, &se) && (se.code == http.StatusUnauthorized || se.code == http.StatusForbidden) {
		return rejected(fmt.Errorf("IPinfo did not accept the access token (HTTP %d)", se.code))
	}
	return err
}
