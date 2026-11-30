// Package api implements Flowalyzer's HTTP API and routes all other requests
// to the web UI.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/version"
)

// contentSecurityPolicy restricts the web UI to its own origin. Inline styles
// are allowed because UI components set positions with style attributes.
const contentSecurityPolicy = "default-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'"

// NewHandler returns the root HTTP handler. Requests under /api/ are handled
// by the API; everything else is passed to ui.
func NewHandler(logger *slog.Logger, ui http.Handler) http.Handler {
	rt := newRouter()
	rt.handle(http.MethodGet, "/api/health", handleHealth)
	rt.mux.HandleFunc("/api/", handleNotFound)
	rt.mux.Handle("/", ui)

	return logRequests(logger, securityHeaders(rt.mux))
}

// router wraps http.ServeMux so that a request to a known API path with the
// wrong method gets 405 Method Not Allowed instead of falling through to the
// /api/ catch-all and getting 404.
type router struct {
	mux     *http.ServeMux
	allowed map[string][]string
}

func newRouter() *router {
	return &router{mux: http.NewServeMux(), allowed: map[string][]string{}}
}

func (rt *router) handle(method, path string, h http.HandlerFunc) {
	rt.mux.HandleFunc(method+" "+path, h)

	if _, seen := rt.allowed[path]; !seen {
		rt.mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Allow", strings.Join(rt.allowed[path], ", "))
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		})
	}

	methods := append(rt.allowed[path], method)
	if method == http.MethodGet {
		// ServeMux routes HEAD to GET handlers.
		methods = append(methods, http.MethodHead)
	}
	slices.Sort(methods)
	rt.allowed[path] = slices.Compact(methods)
}

type healthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok", Version: version.Version})
}

type errorResponse struct {
	Error string `json:"error"`
}

func handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.LogAttrs(r.Context(), slog.LevelDebug, "http request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", rec.status),
			slog.Duration("duration", time.Since(start)),
		)
	})
}
