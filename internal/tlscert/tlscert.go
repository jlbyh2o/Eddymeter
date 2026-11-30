// Package tlscert manages the TLS certificate for the web UI.
//
// On first run Flowalyzer generates a self-signed certificate for the host's
// names and addresses and stores it in PostgreSQL, so it survives restarts
// and container upgrades. A self-signed certificate is renewed automatically
// before it expires.
package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"slices"
	"sync/atomic"
	"time"
)

const (
	// Validity is how long a generated certificate is valid. It stays under
	// the 398-day limit some clients enforce on server certificates.
	Validity = 397 * 24 * time.Hour
	// RenewBefore is how long before expiry a self-signed certificate is
	// replaced.
	RenewBefore = 30 * 24 * time.Hour
	// checkInterval is how often Run checks for expiry.
	checkInterval = 12 * time.Hour
	// backdate covers clocks that are slightly behind on the client.
	backdate = time.Hour
)

// Stored is a certificate and private key as stored in the database.
type Stored struct {
	// CertificatePEM may hold a chain, leaf first.
	CertificatePEM string `json:"certificate"`
	PrivateKeyPEM  string `json:"private_key"`
	// SelfSigned is true for a certificate Flowalyzer generated, which it
	// renews automatically.
	SelfSigned bool `json:"self_signed"`
}

// Store loads and saves the certificate. Load returns ok == false when no
// certificate has been stored.
type Store interface {
	Load(ctx context.Context) (s Stored, ok bool, err error)
	Save(ctx context.Context, s Stored) error
}

// Manager provides the current certificate to the HTTPS server.
type Manager struct {
	store  Store
	logger *slog.Logger
	// Now and Hosts are replaced in tests.
	now   func() time.Time
	hosts func() ([]string, []net.IP)

	current atomic.Pointer[tls.Certificate]
}

// NewManager returns a Manager. Call Init before serving.
func NewManager(store Store, logger *slog.Logger) *Manager {
	return &Manager{store: store, logger: logger, now: time.Now, hosts: localNames}
}

// Init loads the stored certificate, generating and storing a new
// self-signed one if none exists, it cannot be used, or it is a self-signed
// certificate that is about to expire.
func (m *Manager) Init(ctx context.Context) error {
	return m.refresh(ctx)
}

// Run checks the certificate periodically and renews it when needed, until
// ctx is canceled.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.refresh(ctx); err != nil && ctx.Err() == nil {
				m.logger.Error("check TLS certificate", slog.Any("error", err))
			}
		}
	}
}

// TLSConfig returns a server configuration that uses the current
// certificate.
func (m *Manager) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: m.GetCertificate,
	}
}

// GetCertificate returns the current certificate. It is used as
// tls.Config.GetCertificate, so renewals take effect without a restart.
func (m *Manager) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := m.current.Load()
	if cert == nil {
		return nil, errors.New("no TLS certificate is loaded")
	}
	return cert, nil
}

// Leaf returns the current certificate's leaf, or nil before Init.
func (m *Manager) Leaf() *x509.Certificate {
	if cert := m.current.Load(); cert != nil {
		return cert.Leaf
	}
	return nil
}

func (m *Manager) refresh(ctx context.Context) error {
	stored, ok, err := m.store.Load(ctx)
	if err != nil {
		return fmt.Errorf("load TLS certificate: %w", err)
	}

	if ok {
		cert, err := parse(stored)
		switch {
		case err != nil && !stored.SelfSigned && stored.CertificatePEM != "":
			// Never overwrite a certificate an admin provided; serve a
			// temporary one until the problem is fixed.
			m.logger.Error("the stored TLS certificate cannot be used; serving a temporary self-signed certificate",
				slog.Any("error", err))
			if cur := m.current.Load(); cur != nil && m.now().Add(RenewBefore).Before(cur.Leaf.NotAfter) {
				return nil
			}
			return m.generate(ctx, false)
		case err != nil:
			m.logger.Error("the stored TLS certificate cannot be used; generating a new self-signed certificate",
				slog.Any("error", err))
		case stored.SelfSigned && m.now().Add(RenewBefore).After(cert.Leaf.NotAfter):
			m.logger.Info("renewing the self-signed TLS certificate", slog.Time("expires", cert.Leaf.NotAfter))
		default:
			if !stored.SelfSigned && m.now().Add(RenewBefore).After(cert.Leaf.NotAfter) {
				m.logger.Warn("the TLS certificate expires soon; upload a new one", slog.Time("expires", cert.Leaf.NotAfter))
			}
			m.set(cert)
			return nil
		}
	}

	return m.generate(ctx, true)
}

// generate creates a self-signed certificate and starts using it, saving it
// to the store if save is true.
func (m *Manager) generate(ctx context.Context, save bool) error {
	names, ips := m.hosts()
	certPEM, keyPEM, err := Generate(names, ips, m.now())
	if err != nil {
		return err
	}
	stored := Stored{CertificatePEM: string(certPEM), PrivateKeyPEM: string(keyPEM), SelfSigned: true}
	cert, err := parse(stored)
	if err != nil {
		return fmt.Errorf("parse generated certificate: %w", err)
	}
	if save {
		if err := m.store.Save(ctx, stored); err != nil {
			return fmt.Errorf("save TLS certificate: %w", err)
		}
	}
	m.logger.Info("generated a self-signed TLS certificate",
		slog.Any("names", names),
		slog.Any("addresses", ips),
		slog.Time("expires", cert.Leaf.NotAfter),
	)
	m.set(cert)
	return nil
}

func (m *Manager) set(cert *tls.Certificate) {
	if old := m.current.Load(); old == nil || !old.Leaf.Equal(cert.Leaf) {
		m.current.Store(cert)
	}
}

func parse(s Stored) (*tls.Certificate, error) {
	cert, err := tls.X509KeyPair([]byte(s.CertificatePEM), []byte(s.PrivateKeyPEM))
	if err != nil {
		return nil, err
	}
	// X509KeyPair fills in Leaf.
	if cert.Leaf == nil {
		return nil, errors.New("certificate has no leaf")
	}
	return &cert, nil
}

// Generate creates a self-signed ECDSA P-256 server certificate for the
// given DNS names and IP addresses, valid from now for Validity, and returns
// the certificate and private key in PEM form.
func Generate(names []string, ips []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("generate serial number: %w", err)
	}

	commonName := "Flowalyzer"
	if len(names) > 0 {
		commonName = names[0]
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{"Flowalyzer self-signed"}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(Validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("encode key: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

// localNames returns the names and addresses this host is likely reached
// by: its hostname, localhost, and the addresses of its interfaces, except
// link-local ones.
func localNames() ([]string, []net.IP) {
	names := []string{}
	if host, err := os.Hostname(); err == nil && host != "" && host != "localhost" {
		names = append(names, host)
	}
	names = append(names, "localhost")

	ips := []net.IP{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsMulticast() || ipNet.IP.IsUnspecified() {
				continue
			}
			ips = append(ips, ipNet.IP)
		}
	}
	for _, loopback := range []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback} {
		if !slices.ContainsFunc(ips, loopback.Equal) {
			ips = append(ips, loopback)
		}
	}
	return names, ips
}
