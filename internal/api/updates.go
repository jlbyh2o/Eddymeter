package api

import (
	"net/http"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/updates"
)

// WithUpdates adds the API that tells admins about a newer release. status
// returns what the update checker knows. Viewers can't read it.
//
//	GET /api/updates    the running version and the latest release
func WithUpdates(status func() updates.Status) Option {
	return func(rt *router) {
		rt.admin(http.MethodGet, "/api/updates", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, updateStatusFor(status()))
		})
	}
}

type updateStatusJSON struct {
	// Enabled reports whether the check is turned on in the settings.
	Enabled bool `json:"enabled"`
	// CurrentVersion is the running version.
	CurrentVersion string `json:"current_version"`
	// DevelopmentBuild is true for builds that are never checked.
	DevelopmentBuild bool `json:"development_build"`
	// UpdateAvailable reports whether LatestRelease is newer than the
	// running version.
	UpdateAvailable bool `json:"update_available"`
	// LatestRelease is null until a release is known.
	LatestRelease *releaseJSON `json:"latest_release"`
	// CheckedAt is when the last check succeeded, or null.
	CheckedAt *time.Time `json:"checked_at"`
}

type releaseJSON struct {
	Version     string     `json:"version"`
	Tag         string     `json:"tag"`
	URL         string     `json:"url"`
	PublishedAt *time.Time `json:"published_at"`
}

func updateStatusFor(st updates.Status) updateStatusJSON {
	out := updateStatusJSON{
		Enabled:          st.Enabled,
		CurrentVersion:   st.Current,
		DevelopmentBuild: st.DevelopmentBuild,
		UpdateAvailable:  st.UpdateAvailable,
	}
	if !st.CheckedAt.IsZero() {
		t := st.CheckedAt.UTC()
		out.CheckedAt = &t
	}
	if r := st.Latest; r != nil {
		out.LatestRelease = &releaseJSON{Version: r.Version, Tag: r.Tag, URL: r.URL}
		if !r.PublishedAt.IsZero() {
			t := r.PublishedAt.UTC()
			out.LatestRelease.PublishedAt = &t
		}
	}
	return out
}
