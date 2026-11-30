package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// CookieName is the name of the session cookie.
const CookieName = "flowalyzer_session"

// SetSessionCookie stores a session token in the browser.
//
// The cookie is HttpOnly, so scripts cannot read it; Secure, so it is only
// sent over HTTPS (browsers also accept Secure cookies from
// http://localhost, which the development server uses); and SameSite=Strict,
// so browsers never attach it to requests started by another site. The web
// UI is a single-page app that loads without the cookie and then calls the
// API from its own origin, so Strict does not break following a link to it.
func SetSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ClearSessionCookie removes the session cookie from the browser.
func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ChallengeCookieName is the name of the cookie that holds a sign-in
// waiting for its two-factor code.
const ChallengeCookieName = "flowalyzer_2fa"

// challengeCookiePath limits the challenge cookie to the sign-in endpoints.
const challengeCookiePath = "/api/auth/login"

// SetChallengeCookie stores a two-factor challenge in the browser, with the
// same protections as the session cookie. It is sent only to the sign-in
// endpoints.
func SetChallengeCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     ChallengeCookieName,
		Value:    token,
		Path:     challengeCookiePath,
		Expires:  expires,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ClearChallengeCookie removes the two-factor challenge cookie.
func ClearChallengeCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     ChallengeCookieName,
		Value:    "",
		Path:     challengeCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ChallengeToken returns the two-factor challenge from the request's
// cookie, or "".
func ChallengeToken(r *http.Request) string {
	c, err := r.Cookie(ChallengeCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// SessionToken returns the session token from the request's cookie, or "".
func SessionToken(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

type contextKey struct{}

type principal struct {
	user    User
	session Session
}

// UserFromContext returns the signed-in user for a request that passed
// RequireSession, RequireUser, or RequireAdmin.
func UserFromContext(ctx context.Context) (User, bool) {
	p, ok := ctx.Value(contextKey{}).(principal)
	return p.user, ok
}

// SessionFromContext returns the current session for a request that passed
// RequireSession, RequireUser, or RequireAdmin.
func SessionFromContext(ctx context.Context) (Session, bool) {
	p, ok := ctx.Value(contextKey{}).(principal)
	return p.session, ok
}

// EnrollmentRequiredCode is the code in the 403 response to a user who must
// turn on two-factor authentication before doing anything else.
const EnrollmentRequiredCode = "two_factor_enrollment_required"

// access is the level a route requires.
type access int

const (
	// accessSession allows any valid session, including users who must
	// enroll in two-factor first.
	accessSession access = iota
	accessUser
	accessAdmin
)

// RequireSession passes requests with a valid session to next, even from
// users who must turn on two-factor first, and answers all others with 401
// Unauthorized. It is for the few routes such users need: who am I, and
// two-factor enrollment.
func (s *Service) RequireSession(next http.Handler) http.Handler {
	return s.require(next, accessSession)
}

// RequireUser passes requests with a valid session to next and answers all
// others with 401 Unauthorized. When two-factor is required for everyone,
// users without it get 403 Forbidden with EnrollmentRequiredCode.
func (s *Service) RequireUser(next http.Handler) http.Handler {
	return s.require(next, accessUser)
}

// RequireAdmin passes requests from signed-in admins to next. It answers
// requests without a valid session with 401 Unauthorized and requests from
// other users with 403 Forbidden. Like RequireUser, it enforces two-factor
// enrollment.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return s.require(next, accessAdmin)
}

func (s *Service) require(next http.Handler, level access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, sess, err := s.Authenticate(r.Context(), SessionToken(r))
		if errors.Is(err, ErrNoSession) {
			writeError(w, http.StatusUnauthorized, ErrNoSession.Error())
			return
		}
		if err != nil {
			s.logger.Error("check session", slog.Any("error", err))
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if level >= accessUser {
			mustEnroll, err := s.EnrollmentRequired(r.Context(), user)
			if err != nil {
				s.logger.Error("check two-factor policy", slog.Any("error", err))
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if mustEnroll {
				writeCodedError(w, http.StatusForbidden,
					"turn on two-factor authentication to continue", EnrollmentRequiredCode)
				return
			}
		}
		if level == accessAdmin && !user.IsAdmin() {
			writeError(w, http.StatusForbidden, "this action requires the admin role")
			return
		}
		ctx := context.WithValue(r.Context(), contextKey{}, principal{user: user, session: sess})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeCodedError(w, status, message, "")
}

func writeCodedError(w http.ResponseWriter, status int, message, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
		Code  string `json:"code,omitempty"`
	}{message, code})
}
