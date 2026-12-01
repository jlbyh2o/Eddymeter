package refdata

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// DefaultMaxMindURL is the base URL of MaxMind's database downloads. A
// database is downloaded from <base>/<edition ID>/download?suffix=tar.gz,
// with the account ID and license key as HTTP basic authentication. The
// download redirects to a storage host, which must be reachable too.
const DefaultMaxMindURL = "https://download.maxmind.com/geoip/databases"

// maxMindFileDate matches the build date in a MaxMind download's file name,
// such as GeoLite2-ASN_20261127.tar.gz.
var maxMindFileDate = regexp.MustCompile(`_(\d{8})\.tar\.gz$`)

// maxMindRequest returns a request for a GeoLite edition. date, in YYYYMMDD
// form, asks for that release; empty asks for the newest.
func (m *Manager) maxMindRequest(method string, cfg GeoConfig, edition, date string) (request, error) {
	if cfg.MaxMindAccountID == "" || cfg.MaxMindLicenseKey == "" {
		return request{}, rejected(errors.New("enter a MaxMind account ID and license key"))
	}
	q := url.Values{"suffix": {"tar.gz"}}
	if date != "" {
		q.Set("date", date)
	}
	u := m.opts.MaxMindURL + "/" + url.PathEscape(edition) + "/download?" + q.Encode()
	return request{
		method: method, url: u,
		// Go drops the Authorization header when the download redirects to
		// the storage host.
		prepare: func(r *http.Request) { r.SetBasicAuth(cfg.MaxMindAccountID, cfg.MaxMindLicenseKey) },
	}, nil
}

// fetchMaxMind checks the build date of the newest release of a GeoLite
// edition and downloads it if it is newer than the loaded one. The check
// doesn't count against the account's daily download limit.
func fetchMaxMind(ctx context.Context, m *Manager, cfg GeoConfig, f geoFile, loaded string) (*geoDB, []byte, error) {
	version, exact, err := m.maxMindVersion(ctx, cfg, f.remote)
	if err != nil {
		return nil, nil, err
	}
	if version <= loaded {
		return nil, nil, errUpToDate
	}

	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	// Ask for the release that was checked, so the version is right even
	// if a newer one comes out meanwhile. A date from Last-Modified may
	// not be a release date, so then ask for the newest.
	date := ""
	if exact {
		date = strings.ReplaceAll(version, "-", "")
	}
	req, err := m.maxMindRequest(http.MethodGet, cfg, f.remote, date)
	if err != nil {
		return nil, nil, err
	}
	resp, err := m.do(ctx, req)
	if err != nil {
		return nil, nil, maxMindError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := mmdbFromTarGz(resp.Body, req.url)
	if err != nil {
		return nil, nil, err
	}
	db, err := openGeoDB(f.format, f.content, version, data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", req.url, err)
	}
	return db, data, nil
}

// maxMindVersion returns the build date of the newest release of an
// edition, as YYYY-MM-DD, from the headers of a HEAD request. exact
// reports whether it is the release date from the file name, rather than
// the Last-Modified date.
func (m *Manager) maxMindVersion(ctx context.Context, cfg GeoConfig, edition string) (version string, exact bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	req, err := m.maxMindRequest(http.MethodHead, cfg, edition, "")
	if err != nil {
		return "", false, err
	}
	resp, err := m.do(ctx, req)
	if err != nil {
		return "", false, maxMindError(err)
	}
	_ = resp.Body.Close()

	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
		if match := maxMindFileDate.FindStringSubmatch(params["filename"]); match != nil {
			if t, err := time.Parse("20060102", match[1]); err == nil {
				return t.Format(time.DateOnly), true, nil
			}
		}
	}
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		return t.UTC().Format(time.DateOnly), false, nil
	}
	return "", false, fmt.Errorf("%s: the response does not say when the database was built", req.url)
}

// maxMindError explains MaxMind's error statuses.
func maxMindError(err error) error {
	var se *statusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.code {
	case http.StatusUnauthorized:
		return rejected(fmt.Errorf("MaxMind did not accept the account ID and license key (HTTP %d)", se.code))
	case http.StatusTooManyRequests:
		return fmt.Errorf("MaxMind's download limit was reached; try again later (%w)", se)
	}
	return err
}

// testMaxMind checks the account ID and license key with a HEAD request for
// the GeoLite ASN database, which doesn't count against the download limit.
func testMaxMind(ctx context.Context, m *Manager, cfg GeoConfig) error {
	_, _, err := m.maxMindVersion(ctx, cfg, "GeoLite2-ASN")
	return err
}

// mmdbFromTarGz returns the .mmdb file in a MaxMind tar.gz archive, which
// holds it in a directory named after the edition and build date.
func mmdbFromTarGz(r io.Reader, shown string) ([]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", shown, err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("download %s: the archive has no .mmdb file", shown)
		}
		if err != nil {
			return nil, fmt.Errorf("download %s: %w", shown, err)
		}
		if hdr.Typeflag == tar.TypeReg && path.Ext(hdr.Name) == ".mmdb" {
			return readLimited(tr, shown)
		}
	}
}
