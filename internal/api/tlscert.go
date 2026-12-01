package api

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/tlscert"
)

// TLSCertificates manages the web UI's certificate. *tlscert.Manager
// implements it.
type TLSCertificates interface {
	Info() tlscert.Info
	Upload(ctx context.Context, certPEM, keyPEM []byte) (tlscert.Info, error)
	RevertToSelfSigned(ctx context.Context) (tlscert.Info, error)
}

// WithTLSCertificate adds the TLS certificate API. Any signed-in user can
// see the certificate; only admins can change it. Changes apply to new
// connections at once.
//
//	GET  /api/tls-certificate              the certificate being served
//	PUT  /api/tls-certificate              {"certificate": "PEM chain", "private_key": "PEM key"}
//	POST /api/tls-certificate/self-signed  revert to a self-signed certificate
//
// Each returns the certificate being served afterward:
//
//	{"certificate": {...}, "warnings": ["..."], "limits": {...}}
//
// An upload that cannot be used gets 400 with a message for the field, in
// the same form as the settings API:
//
//	{"error": "...", "fields": {"private_key": "..."}}
func WithTLSCertificate(logger *slog.Logger, certs TLSCertificates) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/tls-certificate", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, tlsCertificateResponseFor(r, certs.Info()))
		})
		rt.admin(http.MethodPut, "/api/tls-certificate", handleUploadCertificate(logger, certs))
		rt.admin(http.MethodPost, "/api/tls-certificate/self-signed", handleRevertCertificate(logger, certs))
	}
}

type tlsCertificateResponse struct {
	Certificate tlscert.Info `json:"certificate"`
	// Warnings are problems that do not stop the certificate from being
	// used, such as not covering the address the admin is using.
	Warnings []string             `json:"warnings"`
	Limits   tlsCertificateLimits `json:"limits"`
}

type tlsCertificateLimits struct {
	MaxCertificateBytes int `json:"max_certificate_bytes"`
	MaxPrivateKeyBytes  int `json:"max_private_key_bytes"`
}

func tlsCertificateResponseFor(r *http.Request, info tlscert.Info) tlsCertificateResponse {
	warnings := []string{}
	// A self-signed certificate is untrusted anyway, so its names matter
	// less; an uploaded one that does not cover this address makes
	// browsers warn about it.
	if host := requestHost(r); !info.SelfSigned && info.Leaf != nil && host != "" && info.Leaf.VerifyHostname(host) != nil {
		warnings = append(warnings, fmt.Sprintf(
			"The certificate doesn't cover %s, the address you're using now, so browsers will warn about it there.", host))
	}
	if !info.SelfSigned && info.Leaf != nil && info.Leaf.PublicKeyAlgorithm == x509.Ed25519 {
		warnings = append(warnings,
			"Most browsers don't support Ed25519 certificates, so Flowalyzer serves them the self-signed certificate instead. Use an ECDSA or RSA certificate for browsers.")
	}
	return tlsCertificateResponse{
		Certificate: info,
		Warnings:    warnings,
		Limits: tlsCertificateLimits{
			MaxCertificateBytes: tlscert.MaxCertificateBytes,
			MaxPrivateKeyBytes:  tlscert.MaxPrivateKeyBytes,
		},
	}
}

// requestHost returns the host name or IP address the client used, without
// the port.
func requestHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.Trim(host, "[]"), ".")
}

type uploadCertificateRequest struct {
	Certificate string `json:"certificate"`
	PrivateKey  string `json:"private_key"`
}

func handleUploadCertificate(logger *slog.Logger, certs TLSCertificates) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req uploadCertificateRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		info, err := certs.Upload(r.Context(), []byte(req.Certificate), []byte(req.PrivateKey))
		if v, ok := errors.AsType[*tlscert.ValidationError](err); ok {
			writeJSON(w, http.StatusBadRequest, settingsErrorResponse{
				Error: v.Message, Fields: map[string]string{v.Field: v.Message},
			})
			return
		}
		if err != nil {
			logger.Error("TLS certificate upload failed", slog.Any("error", err))
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		recordAudit(r, "tls.upload", noTarget, "Uploaded a TLS certificate for %s, valid until %s", info.Subject, info.NotAfter.UTC().Format(time.DateOnly))
		user, _ := auth.UserFromContext(r.Context())
		logger.Info("an admin uploaded a TLS certificate",
			slog.String("admin", user.Username), slog.String("subject", info.Subject))
		writeJSON(w, http.StatusOK, tlsCertificateResponseFor(r, info))
	}
}

func handleRevertCertificate(logger *slog.Logger, certs TLSCertificates) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, err := certs.RevertToSelfSigned(r.Context())
		if err != nil {
			logger.Error("reverting to a self-signed TLS certificate failed", slog.Any("error", err))
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		recordAudit(r, "tls.revert", noTarget, "Switched to a self-signed TLS certificate")
		user, _ := auth.UserFromContext(r.Context())
		logger.Info("an admin reverted to a self-signed TLS certificate", slog.String("admin", user.Username))
		writeJSON(w, http.StatusOK, tlsCertificateResponseFor(r, info))
	}
}
