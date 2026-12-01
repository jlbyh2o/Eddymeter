// Package updates checks GitHub for a newer Flowalyzer release, so the UI
// can tell admins about it. It never downloads or installs anything:
// upgrading stays a deliberate "docker compose pull && docker compose up -d".
//
// A Checker asks GitHub's latest-release API shortly after startup and then
// about once a day, only while the check is turned on in the settings, and
// remembers the answer in memory. Development builds, whose version isn't a
// release version, are never checked. Without internet access the check
// fails quietly: failures are logged once per change, not shown in the UI.
package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/version"
)

// DefaultURL is GitHub's API for the latest Flowalyzer release. It leaves
// out drafts and prereleases.
const DefaultURL = "https://api.github.com/repos/jlbyh2o/Flowalyzer/releases/latest"

// releasesPage is linked when a release has no usable page of its own.
const releasesPage = "https://github.com/jlbyh2o/Flowalyzer/releases"

// Defaults.
const (
	// DefaultInterval is the time between checks, give or take
	// DefaultJitter.
	DefaultInterval = 24 * time.Hour
	DefaultJitter   = time.Hour
	// DefaultStartDelay is how long after startup the first check waits,
	// plus up to as long again of jitter, so it doesn't slow startup down.
	DefaultStartDelay = time.Minute
	// requestTimeout bounds each request.
	requestTimeout = 10 * time.Second
	// maxResponse bounds the response body read.
	maxResponse = 1 << 20
)

// Release describes a published Flowalyzer release.
type Release struct {
	// Version is the release's semantic version, such as "1.3.0".
	Version string
	// Tag is its Git tag, such as "v1.3.0".
	Tag string
	// URL is its release notes page.
	URL string
	// PublishedAt is when it was published; zero if unknown.
	PublishedAt time.Time
}

// Status is what the Checker knows.
type Status struct {
	// Enabled reports whether the check is turned on.
	Enabled bool
	// Current is this build's version.
	Current string
	// DevelopmentBuild is true when Current isn't a release version, such
	// as "dev"; such builds are never checked.
	DevelopmentBuild bool
	// Latest is the latest release, or nil if none is known.
	Latest *Release
	// CheckedAt is when the last successful check finished; zero if none
	// has.
	CheckedAt time.Time
	// UpdateAvailable reports whether Latest is newer than Current, and
	// the check is on.
	UpdateAvailable bool
}

// Options configures a Checker. Zero fields take the defaults described.
type Options struct {
	// URL is the latest-release API URL. The default is DefaultURL.
	URL string
	// Current is this build's version. The default is version.Version.
	Current string
	// Enabled reports whether the check is turned on. It is asked before
	// each request; the default is always on.
	Enabled func() bool
	// Client makes the requests. The default has a 10-second timeout.
	Client *http.Client
	// Interval, Jitter, and StartDelay set when checks run. Jitter spreads
	// checks by up to that much either way; a negative Jitter turns it off.
	Interval, Jitter, StartDelay time.Duration
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// Now defaults to time.Now.
	Now func() time.Time
}

// Checker checks for a newer release. It is safe for concurrent use.
type Checker struct {
	opts    Options
	log     *slog.Logger
	current version.Semver
	dev     bool
	wake    chan struct{}

	mu        sync.Mutex
	latest    *Release
	etag      string
	checkedAt time.Time
	// failing holds the last failure, so a failure is logged only when it
	// starts or changes.
	failing string
	// announced is the newest version logged as available.
	announced string
}

// New returns a Checker. Call Run to start checking.
func New(opts Options) *Checker {
	if opts.URL == "" {
		opts.URL = DefaultURL
	}
	if opts.Current == "" {
		opts.Current = version.Version
	}
	if opts.Enabled == nil {
		opts.Enabled = func() bool { return true }
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: requestTimeout}
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Jitter < 0 {
		opts.Jitter = 0
	} else if opts.Jitter == 0 {
		opts.Jitter = DefaultJitter
	}
	if opts.StartDelay <= 0 {
		opts.StartDelay = DefaultStartDelay
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	current, ok := version.ParseRelease(opts.Current)
	return &Checker{
		opts:    opts,
		log:     opts.Logger.With(slog.String("component", "updates")),
		current: current,
		dev:     !ok,
		wake:    make(chan struct{}, 1),
	}
}

// Run checks shortly after it starts and then about once every interval,
// until ctx is canceled. It makes no requests while the check is turned
// off, and none at all for a development build.
func (c *Checker) Run(ctx context.Context) {
	if c.dev {
		c.log.Debug("not checking for new releases: this is a development build",
			slog.String("version", c.opts.Current))
		return
	}
	timer := time.NewTimer(c.opts.StartDelay + rand.N(c.opts.StartDelay)) //nolint:gosec // Jitter, not a secret.
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-c.wake:
			// The check was turned on: check now unless the last check is
			// recent.
			if !c.due() {
				continue
			}
		}
		if c.opts.Enabled() {
			c.check(ctx)
		}
		timer.Reset(c.nextInterval())
	}
}

// Wake asks Run to check now if the last check isn't recent, for example
// because the check was just turned on.
func (c *Checker) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// due reports whether the last successful check is older than the
// interval.
func (c *Checker) due() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkedAt.IsZero() || c.opts.Now().Sub(c.checkedAt) >= c.opts.Interval
}

// nextInterval returns the interval with jitter.
func (c *Checker) nextInterval() time.Duration {
	if c.opts.Jitter <= 0 {
		return c.opts.Interval
	}
	return max(c.opts.Interval-c.opts.Jitter+rand.N(2*c.opts.Jitter), time.Minute) //nolint:gosec // Jitter, not a secret.
}

// Status returns what the Checker knows.
func (c *Checker) Status() Status {
	enabled := c.opts.Enabled()
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{
		Enabled:          enabled,
		Current:          c.opts.Current,
		DevelopmentBuild: c.dev,
		CheckedAt:        c.checkedAt,
	}
	if c.latest != nil {
		latest := *c.latest
		st.Latest = &latest
		if v, ok := version.Parse(latest.Version); ok && enabled && !c.dev {
			st.UpdateAvailable = version.Compare(v, c.current) > 0
		}
	}
	return st
}

// githubRelease is the part of GitHub's release object that is used.
type githubRelease struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
}

// Check asks for the latest release once, unless this is a development
// build, and returns the error if the request fails. Run calls it; it is
// exported for tests and on-demand checks.
func (c *Checker) Check(ctx context.Context) error {
	if c.dev {
		return nil
	}
	err := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.log.Debug("release check failed", slog.Any("error", err))
		if msg := err.Error(); msg != c.failing {
			c.failing = msg
			c.log.Info("could not check for a new Flowalyzer release; will try again later", slog.Any("error", err))
		}
		return err
	}
	if c.failing != "" {
		c.failing = ""
		c.log.Info("checking for new Flowalyzer releases works again")
	}
	if c.latest != nil && c.latest.Version != c.announced {
		if v, ok := version.Parse(c.latest.Version); ok && version.Compare(v, c.current) > 0 {
			c.announced = c.latest.Version
			c.log.Info("a new Flowalyzer release is available",
				slog.String("version", c.latest.Version), slog.String("current", c.opts.Current),
				slog.String("release_notes", c.latest.URL))
		}
	}
	return nil
}

// check is Check without the error, for Run.
func (c *Checker) check(ctx context.Context) { _ = c.Check(ctx) }

// fetch requests the latest release and records the answer.
func (c *Checker) fetch(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.opts.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Flowalyzer/"+c.opts.Current)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	c.mu.Lock()
	if c.etag != "" {
		req.Header.Set("If-None-Match", c.etag)
	}
	c.mu.Unlock()

	resp, err := c.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	var latest *Release
	switch resp.StatusCode {
	case http.StatusNotModified:
		c.mu.Lock()
		c.checkedAt = c.opts.Now()
		c.mu.Unlock()
		return nil
	case http.StatusNotFound:
		// No release has been published yet.
	case http.StatusOK:
		var body githubRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&body); err != nil {
			return fmt.Errorf("read the latest release: %w", err)
		}
		latest = releaseFrom(body)
	default:
		return fmt.Errorf("latest release request: %s", resp.Status)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = latest
	c.etag = ""
	if resp.StatusCode == http.StatusOK {
		c.etag = resp.Header.Get("ETag")
	}
	c.checkedAt = c.opts.Now()
	return nil
}

// releaseFrom returns the release GitHub described, or nil if it isn't a
// published, stable release with a semantic version tag.
func releaseFrom(r githubRelease) *Release {
	if r.Draft || r.Prerelease {
		return nil
	}
	v, ok := version.ParseRelease(r.TagName)
	if !ok || v.Prerelease != "" {
		return nil
	}
	page := releasesPage + "/tag/" + url.PathEscape(r.TagName)
	if u, err := url.Parse(r.HTMLURL); err == nil && u.Scheme == "https" && u.Host == "github.com" {
		page = u.String()
	}
	return &Release{Version: v.String(), Tag: r.TagName, URL: page, PublishedAt: r.PublishedAt}
}
