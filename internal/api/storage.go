package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jlbyh2o/Flowalyzer/internal/storage"
)

// WithStorage adds the API that reports the disk space flow data uses and
// projects what the saved retention needs. report measures it. Viewers
// can't read it.
//
//	GET /api/storage    sizes, growth per day, free space, and projection
func WithStorage(logger *slog.Logger, report func(ctx context.Context) (storage.Report, error)) Option {
	return func(rt *router) {
		rt.admin(http.MethodGet, "/api/storage", func(w http.ResponseWriter, r *http.Request) {
			rep, err := report(r.Context())
			if err != nil {
				logger.Error("read storage usage", slog.Any("error", err))
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "The disk usage could not be read from ClickHouse."})
				return
			}
			writeJSON(w, http.StatusOK, rep)
		})
	}
}
