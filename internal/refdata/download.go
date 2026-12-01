package refdata

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxDatabaseSize bounds a decompressed database download. DB-IP Lite and
// GeoLite files are about 10 MB, IPinfo Lite about 25 MB.
const maxDatabaseSize = 256 << 20

// maxErrorBody bounds the part of an error response shown to the user.
const maxErrorBody = 200

// request describes a download request.
type request struct {
	method string
	url    string
	// shown is the URL as it may appear in messages, without credentials.
	shown string
	// prepare, if set, adds credentials or headers.
	prepare func(*http.Request)
	// secret, if set, is a credential in the URL, removed from errors.
	secret string
}

// redact removes the request's secret from an error message, keeping the
// error's type for classify.
func (r request) redact(err error) error {
	if err == nil || r.secret == "" {
		return err
	}
	msg := err.Error()
	for _, s := range []string{r.secret, url.QueryEscape(r.secret)} {
		msg = strings.ReplaceAll(msg, s, "REDACTED")
	}
	if msg == err.Error() {
		return err
	}
	return redactedError{msg: msg, err: err}
}

// redactedError is an error with a credential removed from its message.
type redactedError struct {
	msg string
	err error
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }

// do sends a request and returns the response if its status is 200 or 206.
// Errors never contain the request's credentials.
func (m *Manager) do(ctx context.Context, r request) (*http.Response, error) {
	if r.shown == "" {
		r.shown = r.url
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid URL", r.shown)
	}
	req.Header.Set("User-Agent", m.userAgent)
	if r.prepare != nil {
		r.prepare(req)
	}
	resp, err := m.opts.Client.Do(req)
	if err != nil {
		// The error repeats the URL, which can hold a token.
		return nil, r.redact(err)
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	err = &statusError{code: resp.StatusCode, url: r.shown, body: errorBody(resp.Body)}
	// Only the source itself judges credentials: a storage host it
	// redirects to, or a proxy, may refuse for other reasons.
	if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) &&
		resp.Request.URL.Host == req.URL.Host {
		err = rejected(err)
	}
	return nil, r.redact(err)
}

// rejectedError marks an error caused by missing or refused credentials.
type rejectedError struct{ err error }

func (e rejectedError) Error() string   { return e.err.Error() }
func (e rejectedError) Unwrap() []error { return []error{e.err, ErrRejected} }

// rejected marks err as caused by missing or refused credentials, which
// classify reports as StateRejected.
func rejected(err error) error { return rejectedError{err: err} }

// statusError is a download that failed with an HTTP error status.
type statusError struct {
	code int
	url  string
	body string
}

func (e *statusError) Error() string {
	msg := fmt.Sprintf("download %s: HTTP %d", e.url, e.code)
	if e.body != "" {
		msg += ": " + e.body
	}
	return msg
}

// errorBody returns the start of a plain-text error response, the
// explanation some download servers give, on one line. HTML pages and other
// formats return "".
func errorBody(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, maxErrorBody+1))
	text := strings.Join(strings.Fields(string(raw)), " ")
	if text == "" || strings.HasPrefix(text, "<") || strings.ContainsFunc(text, func(r rune) bool {
		return r == unicode.ReplacementChar || unicode.IsControl(r)
	}) {
		return ""
	}
	if len(raw) > maxErrorBody {
		cut := min(len(text), maxErrorBody)
		for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = strings.TrimRightFunc(text[:cut], unicode.IsSpace) + "…"
	}
	return text
}

// fetchGzip downloads a gzip-compressed file and returns it decompressed.
// A missing file returns errNotPublished.
func (m *Manager) fetchGzip(ctx context.Context, url string) ([]byte, error) {
	resp, err := m.do(ctx, request{method: http.MethodGet, url: url})
	if err != nil {
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			return nil, errNotPublished
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	return readLimited(gz, url)
}

// readLimited reads a database of at most maxDatabaseSize bytes.
func readLimited(r io.Reader, shown string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDatabaseSize+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", shown, err)
	}
	if len(data) > maxDatabaseSize {
		return nil, fmt.Errorf("download %s: larger than %d bytes", shown, maxDatabaseSize)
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

// classify tells a failure to reach the download server, which usually
// means there is no internet access, and a refused credential from other
// failures.
func classify(err error) State {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var netErr net.Error
	switch {
	case errors.Is(err, ErrRejected):
		return StateRejected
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
