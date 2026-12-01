package api

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/tlscert"
)

type memoryCertStore struct {
	mu     sync.Mutex
	stored *tlscert.Stored
}

func (m *memoryCertStore) Load(context.Context) (tlscert.Stored, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stored == nil {
		return tlscert.Stored{}, false, nil
	}
	return *m.stored, true, nil
}

func (m *memoryCertStore) Save(_ context.Context, s tlscert.Stored) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stored = &s
	return nil
}

func uploadBody(t *testing.T, names ...string) string {
	t.Helper()
	certPEM, keyPEM, err := tlscert.Generate(names, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]string{"certificate": string(certPEM), "private_key": string(keyPEM)})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// setupTLSCertificate returns signed-in admin and viewer clients for a
// handler with the TLS certificate API.
func setupTLSCertificate(t *testing.T, extra ...Option) (admin, viewer *client) {
	t.Helper()
	certs := tlscert.NewManager(&memoryCertStore{}, slog.New(slog.DiscardHandler))
	if err := certs.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, _ := newTestHandlerWithAuth(nil, append(extra, WithTLSCertificate(slog.New(slog.DiscardHandler), certs))...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer
}

func TestTLSCertificateAccess(t *testing.T) {
	admin, viewer := setupTLSCertificate(t)
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/tls-certificate", ""), http.StatusUnauthorized)
	body := decode[tlsCertificateResponse](t, viewer.do(http.MethodGet, "/api/tls-certificate", ""))
	if !body.Certificate.SelfSigned || body.Certificate.FingerprintSHA256 == "" {
		t.Errorf("viewer: %+v", body.Certificate)
	}

	upload := uploadBody(t, "example.com")
	expectStatus(t, viewer.do(http.MethodPut, "/api/tls-certificate", upload), http.StatusForbidden)
	expectStatus(t, anon.do(http.MethodPut, "/api/tls-certificate", upload), http.StatusUnauthorized)
	expectStatus(t, viewer.do(http.MethodPost, "/api/tls-certificate/self-signed", ""), http.StatusForbidden)
	expectStatus(t, admin.do(http.MethodPost, "/api/tls-certificate", upload), http.StatusMethodNotAllowed)
}

func TestTLSCertificateUploadAndRevert(t *testing.T) {
	admin, _ := setupTLSCertificate(t)
	original := decode[tlsCertificateResponse](t, admin.do(http.MethodGet, "/api/tls-certificate", ""))
	if original.Limits.MaxCertificateBytes != tlscert.MaxCertificateBytes || len(original.Warnings) != 0 {
		t.Errorf("GET = %+v", original)
	}

	// httptest requests are for example.com, which this certificate covers.
	body := decode[tlsCertificateResponse](t, admin.do(http.MethodPut, "/api/tls-certificate", uploadBody(t, "example.com")))
	if body.Certificate.SelfSigned || body.Certificate.Subject != "CN=example.com,O=Flowalyzer self-signed" ||
		strings.Join(body.Certificate.DNSNames, ",") != "example.com" || len(body.Warnings) != 0 {
		t.Errorf("upload = %+v", body)
	}

	// One that doesn't is accepted with a warning, here and when shown later.
	body = decode[tlsCertificateResponse](t, admin.do(http.MethodPut, "/api/tls-certificate", uploadBody(t, "other.example")))
	if len(body.Warnings) != 1 || !strings.Contains(body.Warnings[0], "doesn't cover example.com") {
		t.Errorf("warnings = %q", body.Warnings)
	}
	body = decode[tlsCertificateResponse](t, admin.do(http.MethodGet, "https://other.example:8443/api/tls-certificate", ""))
	if len(body.Warnings) != 0 {
		t.Errorf("warnings for a covered host with a port = %q", body.Warnings)
	}

	reverted := decode[tlsCertificateResponse](t, admin.do(http.MethodPost, "/api/tls-certificate/self-signed", ""))
	if !reverted.Certificate.SelfSigned || reverted.Certificate.FingerprintSHA256 != original.Certificate.FingerprintSHA256 {
		t.Errorf("revert = %+v", reverted.Certificate)
	}
}

func TestTLSCertificateUploadErrors(t *testing.T) {
	admin, _ := setupTLSCertificate(t)
	rec := admin.do(http.MethodPut, "/api/tls-certificate", `{"certificate":"","private_key":""}`)
	expectStatus(t, rec, http.StatusBadRequest)
	body := decode[settingsErrorResponse](t, rec)
	if body.Fields["certificate"] == "" || body.Error != body.Fields["certificate"] {
		t.Errorf("error = %+v", body)
	}

	var upload map[string]string
	if err := json.Unmarshal([]byte(uploadBody(t, "example.com")), &upload); err != nil {
		t.Fatal(err)
	}
	other := map[string]string{}
	if err := json.Unmarshal([]byte(uploadBody(t, "example.com")), &other); err != nil {
		t.Fatal(err)
	}
	upload["private_key"] = other["private_key"]
	mismatched, _ := json.Marshal(upload)
	rec = admin.do(http.MethodPut, "/api/tls-certificate", string(mismatched))
	expectStatus(t, rec, http.StatusBadRequest)
	if body := decode[settingsErrorResponse](t, rec); !strings.Contains(body.Fields["private_key"], "doesn't match") {
		t.Errorf("error = %+v", body)
	}
}

func TestRequestHost(t *testing.T) {
	for host, want := range map[string]string{
		"example.com":         "example.com",
		"example.com:8443":    "example.com",
		"192.0.2.1:8443":      "192.0.2.1",
		"[2001:db8::1]:8443":  "2001:db8::1",
		"[2001:db8::1]":       "2001:db8::1",
		"flowalyzer.example.": "flowalyzer.example",
	} {
		r, _ := http.NewRequest(http.MethodGet, "/", nil)
		r.Host = host
		if got := requestHost(r); got != want {
			t.Errorf("requestHost(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestTLSCertificateEd25519Warning(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.Host = "flows.example"
	leaf := &x509.Certificate{PublicKeyAlgorithm: x509.Ed25519, DNSNames: []string{"flows.example"}}
	body := tlsCertificateResponseFor(r, tlscert.Info{Leaf: leaf})
	if len(body.Warnings) != 1 || !strings.Contains(body.Warnings[0], "Ed25519") {
		t.Errorf("warnings = %q", body.Warnings)
	}
	if body := tlsCertificateResponseFor(r, tlscert.Info{Leaf: leaf, SelfSigned: true}); len(body.Warnings) != 0 {
		t.Errorf("self-signed warnings = %q", body.Warnings)
	}
}
