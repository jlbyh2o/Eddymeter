// Package api implements Flowalyzer's HTTP API and routes all other requests
// to the web UI.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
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

// healthCheckTimeout bounds each dependency check in /api/health.
const healthCheckTimeout = 2 * time.Second

// HealthCheck reports whether a dependency, such as a database, is usable.
type HealthCheck func(ctx context.Context) error

// NewHandler returns the root HTTP handler. Requests under /api/ are handled
// by the API; everything else is passed to ui. checks are run by the health
// endpoint, keyed by component name. authn checks sessions and roles; opts add
// optional endpoints.
func NewHandler(logger *slog.Logger, ui http.Handler, checks map[string]HealthCheck, authn *auth.Service, opts ...Option) http.Handler {
	rt := newRouter(authn)
	rt.public(http.MethodGet, "/api/health", healthHandler(logger, checks))
	registerAuthRoutes(rt, logger, authn)
	registerUserRoutes(rt, logger, authn)
	for _, opt := range opts {
		opt(rt)
	}
	rt.mux.HandleFunc("/api/", handleNotFound)
	rt.mux.Handle("/", ui)

	var h http.Handler = rt.mux
	if rt.audit != nil {
		h = rt.audit.middleware(h)
	}
	return logRequests(logger, securityHeaders(crossOriginProtection(h)))
}

// crossOriginProtection rejects state-changing requests (POST, PUT, PATCH,
// DELETE) that a browser sends on behalf of another site.
//
// Go's http.CrossOriginProtection is used instead of CSRF tokens. It relies
// on the Sec-Fetch-Site header, which all current browsers send, and falls
// back to comparing the Origin and Host headers. That protects the JSON API
// without token plumbing in the single-page app. Two more layers back it up:
// the session cookie is SameSite=Strict, so browsers do not attach it to
// cross-site requests at all, and request bodies must be application/json,
// which a cross-site HTML form cannot send.
func crossOriginProtection(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "cross-origin request rejected"})
	}))
	return cop.Handler(next)
}

// router wraps http.ServeMux so that a request to a known API path with the
// wrong method gets 405 Method Not Allowed instead of falling through to the
// /api/ catch-all and getting 404.
//
// Routes are registered with one of three access levels: public (no
// sign-in), user (any signed-in user), or admin. Viewers can read, filter,
// and export data, so read-only routes normally use user; anything that
// changes configuration uses admin. A fourth level, session, is only for the
// routes a user needs while two-factor enrollment is required of them.
type router struct {
	mux     *http.ServeMux
	authn   *auth.Service
	allowed map[string][]string
	// audit records changes in the audit log; nil without WithAudit.
	audit *auditRecorder
}

func newRouter(authn *auth.Service) *router {
	return &router{mux: http.NewServeMux(), authn: authn, allowed: map[string][]string{}}
}

// public registers a route that needs no sign-in.
func (rt *router) public(method, path string, h http.HandlerFunc) {
	rt.handle(method, path, h)
}

// session registers a route for any signed-in user, including one who must
// turn on two-factor before using anything else.
func (rt *router) session(method, path string, h http.HandlerFunc) {
	rt.handle(method, path, rt.authn.RequireSession(h))
}

// user registers a route for any signed-in user.
func (rt *router) user(method, path string, h http.HandlerFunc) {
	rt.handle(method, path, rt.authn.RequireUser(h))
}

// admin registers a route for signed-in admins only.
func (rt *router) admin(method, path string, h http.HandlerFunc) {
	rt.handle(method, path, rt.authn.RequireAdmin(h))
}

func (rt *router) handle(method, path string, h http.Handler) {
	rt.mux.Handle(method+" "+path, h)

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
	Status     string            `json:"status"`
	Version    string            `json:"version"`
	Components map[string]string `json:"components,omitempty"`
}

// healthHandler reports "ok" when every check passes, or "unavailable" with
// HTTP 503 when any fails. Error details are logged, not returned, so the
// endpoint does not leak internal information.
func healthHandler(logger *slog.Logger, checks map[string]HealthCheck) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp := healthResponse{Status: "ok", Version: version.Version}
		if len(checks) > 0 {
			resp.Components = make(map[string]string, len(checks))
		}
		for name, check := range checks {
			ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
			err := check(ctx)
			cancel()
			if err != nil {
				logger.Warn("health check failed", slog.String("component", name), slog.Any("error", err))
				resp.Components[name] = "unavailable"
				resp.Status = "unavailable"
				continue
			}
			resp.Components[name] = "ok"
		}

		status := http.StatusOK
		if resp.Status != "ok" {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, resp)
	}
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
