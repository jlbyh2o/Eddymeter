package refdata

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// DefaultIP2LocationURL is where IP2Location publishes its LITE databases.
// A database is downloaded from <url>?token=<download token>&file=<code>,
// which redirects to a storage host that must be reachable too. The
// download is a ZIP file holding the MMDB file.
const DefaultIP2LocationURL = "https://www.ip2location.com/download"

// releaseBuildSlack is how long before its release day a release may have
// been built: IP2Location builds the release of the 1st on the last day of
// the month before.
const releaseBuildSlack = 3 * 24 * time.Hour

// zipMagic starts every ZIP file.
var zipMagic = []byte("PK\x03\x04")

// ip2locationReleased returns when the newest IP2Location LITE release that
// can be out at now became available to download. IP2Location publishes on
// the 1st and 15th (UTC); a day later, the release is surely out.
func ip2locationReleased(now time.Time) time.Time {
	y, mo, d := now.UTC().Date()
	switch {
	case d >= 16:
		return time.Date(y, mo, 16, 0, 0, 0, 0, time.UTC)
	case d >= 2:
		return time.Date(y, mo, 2, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(y, mo-1, 16, 0, 0, 0, 0, time.UTC)
	}
}

// ip2locationRequest returns a request for an IP2Location LITE database,
// named by its download code, such as DB1LITEMMDB.
func (m *Manager) ip2locationRequest(cfg GeoConfig, code string) (request, error) {
	if cfg.IP2LocationToken == "" {
		return request{}, rejected(errors.New("enter an IP2Location download token"))
	}
	u, err := url.Parse(m.opts.IP2LocationURL)
	if err != nil {
		return request{}, fmt.Errorf("invalid IP2Location URL: %w", err)
	}
	q := u.Query()
	q.Set("file", code)
	u.RawQuery = q.Encode()
	shown := u.String()
	q.Set("token", cfg.IP2LocationToken)
	u.RawQuery = q.Encode()
	return request{method: http.MethodGet, url: u.String(), shown: shown, secret: cfg.IP2LocationToken}, nil
}

// fetchIP2Location downloads an IP2Location LITE database. Its version is
// the day it was built, from its metadata. There is no way to check for a
// newer release without downloading it, so the source's released function
// limits downloads to one per release.
func fetchIP2Location(ctx context.Context, m *Manager, cfg GeoConfig, f geoFile, loaded string) (*geoDB, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := m.ip2locationRequest(cfg, f.remote)
	if err != nil {
		return nil, nil, err
	}
	resp, err := m.do(ctx, req)
	if err != nil {
		return nil, nil, ip2locationError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readLimited(resp.Body, req.shown)
	if err != nil {
		return nil, nil, req.redact(err)
	}
	if !bytes.HasPrefix(body, zipMagic) {
		// Refusals come as text with status 200.
		return nil, nil, req.redact(ip2locationReply(req.shown, body))
	}
	data, err := mmdbFromZip(body, req.shown)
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

// ip2locationReply explains a text reply in place of a database, such as
// "NO PERMISSION" for an unknown token.
func ip2locationReply(shown string, body []byte) error {
	text := errorBody(bytes.NewReader(body))
	upper := strings.ToUpper(text)
	switch {
	case strings.Contains(upper, "NO PERMISSION"):
		return rejected(errors.New("IP2Location did not accept the download token"))
	case strings.Contains(upper, "LIMIT") || strings.Contains(upper, "TIMES"):
		return fmt.Errorf("IP2Location's download limit was reached; Eddymeter tries again later (%s)", text)
	case text != "":
		return fmt.Errorf("download %s: IP2Location replied %q instead of sending the database", shown, text)
	default:
		return fmt.Errorf("download %s: the response is not a ZIP file", shown)
	}
}

// ip2locationError explains IP2Location's error statuses.
func ip2locationError(err error) error {
	var se *statusError
	if errors.As(err, &se) && (se.code == http.StatusUnauthorized || se.code == http.StatusForbidden) {
		return rejected(fmt.Errorf("IP2Location did not accept the download token (HTTP %d)", se.code))
	}
	return err
}

// testIP2Location checks only that a token is set: every request for a
// database counts as a download, so the token is checked by the first
// download after it is saved.
func testIP2Location(_ context.Context, _ *Manager, cfg GeoConfig) error {
	if cfg.IP2LocationToken == "" {
		return rejected(errors.New("enter an IP2Location download token"))
	}
	return nil
}

// mmdbFromZip returns the .mmdb file in an IP2Location ZIP file, which also
// holds a license and a readme.
func mmdbFromZip(body []byte, shown string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", shown, err)
	}
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || !strings.EqualFold(path.Ext(zf.Name), ".mmdb") {
			continue
		}
		if zf.UncompressedSize64 > maxDatabaseSize {
			return nil, fmt.Errorf("download %s: larger than %d bytes", shown, maxDatabaseSize)
		}
		r, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("download %s: %w", shown, err)
		}
		defer func() { _ = r.Close() }()
		return readLimited(r, shown)
	}
	return nil, fmt.Errorf("download %s: the ZIP file has no .mmdb file", shown)
}
