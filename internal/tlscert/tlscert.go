// Package tlscert manages the TLS certificate for the web UI.
//
// On first run Flowalyzer generates a self-signed certificate for the host's
// names and addresses and stores it in PostgreSQL, so it survives restarts
// and container upgrades. A self-signed certificate is renewed automatically
// before it expires.
//
// An admin can upload a certificate and key instead (see Manager.Upload) and
// later revert to a self-signed one. Either takes effect for new
// connections immediately, without a restart.
package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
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
	CertificatePEM string
	PrivateKeyPEM  string
	// SelfSigned is true for a certificate Flowalyzer generated, which it
	// renews automatically.
	SelfSigned bool
	// Fallback is the self-signed certificate that was in use when an
	// admin uploaded this one. It is served again on "revert to a
	// self-signed certificate", so browsers that trusted it still do, and
	// while an uploaded certificate cannot be used.
	Fallback *Stored
	// KeyError is set by a Store that could not read the private key, such
	// as when it cannot be decrypted.
	KeyError error

	// sealedKey is the encrypted key PostgresStore could not decrypt. Save
	// writes it back unchanged, so saving a certificate whose key cannot be
	// read does not lose the key.
	sealedKey string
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

	// mu serializes changes, so a periodic check cannot undo an upload.
	mu      sync.Mutex
	current atomic.Pointer[active]
}

// active is the certificate being served.
type active struct {
	cert       *tls.Certificate
	selfSigned bool
	// fallback is the self-signed certificate kept with an uploaded one. It
	// is served to clients that cannot use the uploaded one, such as
	// browsers given an Ed25519 certificate, so they are not locked out.
	fallback *tls.Certificate
	// problem explains why an uploaded certificate is not being served.
	problem string
	// unsaved is the temporary certificate served with problem, if it could
	// not be saved as the upload's fallback. Saving is tried again later.
	unsaved *Stored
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

// Reload reads the stored certificate again and starts serving it, after
// it was changed without the Manager, such as by restoring a configuration
// backup. A certificate that can't be used is handled as by Init.
func (m *Manager) Reload(ctx context.Context) error {
	return m.refresh(ctx)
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
// tls.Config.GetCertificate, so a new certificate is used for new
// handshakes as soon as it is set, without a restart, and connections
// already open are unaffected. A client that cannot use an uploaded
// certificate gets the self-signed one kept with it, if there is one.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cur := m.current.Load()
	if cur == nil {
		return nil, errors.New("no TLS certificate is loaded")
	}
	if cur.fallback != nil && hello != nil && hello.SupportsCertificate(cur.cert) != nil &&
		hello.SupportsCertificate(cur.fallback) == nil {
		return cur.fallback, nil
	}
	return cur.cert, nil
}

// Leaf returns the current certificate's leaf, or nil before Init.
func (m *Manager) Leaf() *x509.Certificate {
	if cur := m.current.Load(); cur != nil {
		return cur.cert.Leaf
	}
	return nil
}

// Info describes the certificate being served.
type Info struct {
	// Subject and Issuer are distinguished names, such as
	// "CN=flowalyzer.example,O=Example".
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	DNSNames    []string  `json:"dns_names"`
	IPAddresses []string  `json:"ip_addresses"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	// FingerprintSHA256 is the SHA-256 hash of the leaf certificate, as
	// colon-separated uppercase hex.
	FingerprintSHA256 string `json:"fingerprint_sha256"`
	// ChainLength counts the certificates served, including the leaf.
	ChainLength int `json:"chain_length"`
	// SelfSigned is true for a certificate Flowalyzer generated, and false
	// for one an admin uploaded.
	SelfSigned bool `json:"self_signed"`
	// ExpiresSoon is true within RenewBefore of NotAfter; Expired once it
	// has passed.
	ExpiresSoon bool `json:"expires_soon"`
	Expired     bool `json:"expired"`
	// Problem explains why the uploaded certificate is not being served
	// and a temporary self-signed one is; it is empty otherwise.
	Problem string `json:"problem,omitempty"`

	// Leaf is the parsed leaf certificate.
	Leaf *x509.Certificate `json:"-"`
}

// Info describes the certificate being served. It returns the zero Info
// before Init.
func (m *Manager) Info() Info {
	cur := m.current.Load()
	if cur == nil {
		return Info{}
	}
	leaf := cur.cert.Leaf
	sum := sha256.Sum256(leaf.Raw)
	hexSum := strings.ToUpper(hex.EncodeToString(sum[:]))
	pairs := make([]string, 0, len(sum))
	for i := 0; i < len(hexSum); i += 2 {
		pairs = append(pairs, hexSum[i:i+2])
	}
	ips := make([]string, 0, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		ips = append(ips, ip.String())
	}
	now := m.now()
	return Info{
		Subject:           leaf.Subject.String(),
		Issuer:            leaf.Issuer.String(),
		DNSNames:          append([]string{}, leaf.DNSNames...),
		IPAddresses:       ips,
		NotBefore:         leaf.NotBefore,
		NotAfter:          leaf.NotAfter,
		FingerprintSHA256: strings.Join(pairs, ":"),
		ChainLength:       len(cur.cert.Certificate),
		SelfSigned:        cur.selfSigned,
		ExpiresSoon:       now.Add(RenewBefore).After(leaf.NotAfter),
		Expired:           now.After(leaf.NotAfter),
		Problem:           cur.problem,
		Leaf:              leaf,
	}
}

// Upload checks a PEM certificate chain and private key with ParseUpload,
// stores them, and starts serving them. Validation errors are
// *ValidationError.
func (m *Manager) Upload(ctx context.Context, certPEM, keyPEM []byte) (Info, error) {
	stored, cert, err := ParseUpload(certPEM, keyPEM, m.now())
	if err != nil {
		return Info{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	prev, ok, err := m.store.Load(ctx)
	if err != nil {
		return Info{}, fmt.Errorf("load TLS certificate: %w", err)
	}
	if ok {
		stored.Fallback = fallbackOf(prev)
	}
	if err := m.store.Save(ctx, stored); err != nil {
		return Info{}, fmt.Errorf("save TLS certificate: %w", err)
	}
	m.current.Store(&active{cert: cert, fallback: parseFallback(stored)})
	info := m.Info()
	m.logger.Info("TLS certificate uploaded",
		slog.String("subject", info.Subject),
		slog.String("issuer", info.Issuer),
		slog.Time("expires", info.NotAfter),
		slog.String("sha256", info.FingerprintSHA256),
	)
	return info, nil
}

// RevertToSelfSigned replaces an uploaded certificate with a self-signed
// one and starts serving it. It reuses the self-signed certificate that was
// in use before the upload if it is still usable, and generates a new one
// otherwise. It does nothing if a self-signed certificate is in use.
func (m *Manager) RevertToSelfSigned(ctx context.Context) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored, ok, err := m.store.Load(ctx)
	if err != nil {
		return Info{}, fmt.Errorf("load TLS certificate: %w", err)
	}
	if ok && stored.SelfSigned {
		if cert, err := m.usableSelfSigned(stored); err == nil {
			m.set(&active{cert: cert, selfSigned: true})
			return m.Info(), nil
		}
	}
	if ok && stored.Fallback != nil {
		if cert, err := m.usableSelfSigned(*stored.Fallback); err == nil {
			if err := m.store.Save(ctx, *stored.Fallback); err != nil {
				return Info{}, fmt.Errorf("save TLS certificate: %w", err)
			}
			m.set(&active{cert: cert, selfSigned: true})
			info := m.Info()
			m.logger.Info("TLS certificate reverted to the previous self-signed certificate",
				slog.Time("expires", info.NotAfter), slog.String("sha256", info.FingerprintSHA256))
			return info, nil
		}
	}
	if err := m.generate(ctx); err != nil {
		return Info{}, err
	}
	m.logger.Info("TLS certificate reverted to a new self-signed certificate")
	return m.Info(), nil
}

// fallbackOf returns the self-signed certificate to keep when s is
// replaced by an uploaded one.
func fallbackOf(s Stored) *Stored {
	if !s.SelfSigned {
		if s.Fallback == nil {
			return nil
		}
		s = *s.Fallback
	}
	if s.KeyError != nil || s.PrivateKeyPEM == "" {
		return nil
	}
	s.Fallback = nil
	return &s
}

// parseFallback returns the self-signed certificate kept with s, or nil.
func parseFallback(s Stored) *tls.Certificate {
	if s.Fallback == nil {
		return nil
	}
	cert, err := parse(*s.Fallback)
	if err != nil {
		return nil
	}
	return cert
}

// usableSelfSigned parses a stored self-signed certificate and checks it is
// not due for renewal.
func (m *Manager) usableSelfSigned(s Stored) (*tls.Certificate, error) {
	cert, err := parse(s)
	if err != nil {
		return nil, err
	}
	if m.now().Add(RenewBefore).After(cert.Leaf.NotAfter) {
		return nil, errors.New("the self-signed certificate is due for renewal")
	}
	return cert, nil
}

func (m *Manager) refresh(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored, ok, err := m.store.Load(ctx)
	if err != nil {
		return fmt.Errorf("load TLS certificate: %w", err)
	}

	if ok {
		cert, err := parse(stored)
		switch {
		case err != nil && !stored.SelfSigned && stored.CertificatePEM != "":
			// Never overwrite a certificate an admin provided; serve a
			// self-signed one until the problem is fixed.
			problem := fmt.Sprintf("The uploaded certificate cannot be used: %v. Upload it again, or revert to a self-signed certificate.", err)
			m.logger.Error("the stored TLS certificate cannot be used; serving a temporary self-signed certificate",
				slog.Any("error", err))
			if stored.Fallback != nil {
				if fallback, err := m.usableSelfSigned(*stored.Fallback); err == nil {
					m.set(&active{cert: fallback, selfSigned: true, problem: problem})
					return nil
				}
			}
			return m.serveTemporary(ctx, stored, problem)
		case err != nil:
			m.logger.Error("the stored TLS certificate cannot be used; generating a new self-signed certificate",
				slog.Any("error", err))
		case stored.SelfSigned && m.now().Add(RenewBefore).After(cert.Leaf.NotAfter):
			m.logger.Info("renewing the self-signed TLS certificate", slog.Time("expires", cert.Leaf.NotAfter))
		default:
			if !stored.SelfSigned && m.now().Add(RenewBefore).After(cert.Leaf.NotAfter) {
				m.logger.Warn("the TLS certificate expires soon; upload a new one", slog.Time("expires", cert.Leaf.NotAfter))
			}
			m.set(&active{cert: cert, selfSigned: stored.SelfSigned, fallback: parseFallback(stored)})
			return nil
		}
	}

	return m.generate(ctx)
}

// generate creates a self-signed certificate, saves it, and starts using
// it.
func (m *Manager) generate(ctx context.Context) error {
	stored, cert, err := m.newSelfSigned()
	if err != nil {
		return err
	}
	if err := m.store.Save(ctx, stored); err != nil {
		return fmt.Errorf("save TLS certificate: %w", err)
	}
	m.set(&active{cert: cert, selfSigned: true})
	return nil
}

// serveTemporary serves a self-signed certificate while the uploaded
// certificate in stored cannot be used and has no usable fallback. It keeps
// serving the current temporary certificate if there is one, and generates
// one otherwise. The certificate is saved as the upload's fallback, so
// restarts serve the same one until an admin fixes or replaces the upload,
// which is kept. A failed save is logged and tried again on the next check,
// since the certificate can be served anyway.
func (m *Manager) serveTemporary(ctx context.Context, stored Stored, problem string) error {
	// A fallback that only can't be decrypted is kept rather than replaced:
	// it can be used again once the encryption key that sealed it is back.
	keep := stored.Fallback != nil && stored.Fallback.KeyError != nil
	if cur := m.current.Load(); cur != nil && cur.selfSigned && m.now().Add(RenewBefore).Before(cur.cert.Leaf.NotAfter) {
		next := &active{cert: cur.cert, selfSigned: true, problem: problem, unsaved: cur.unsaved}
		if next.unsaved != nil && !keep {
			next.unsaved = m.saveFallback(ctx, stored, *next.unsaved)
		}
		m.set(next)
		return nil
	}
	fallback, cert, err := m.newSelfSigned()
	if err != nil {
		return err
	}
	next := &active{cert: cert, selfSigned: true, problem: problem}
	if !keep {
		next.unsaved = m.saveFallback(ctx, stored, fallback)
	}
	m.set(next)
	return nil
}

// saveFallback saves fallback with the uploaded certificate in stored. It
// returns fallback if the save failed, so it can be tried again, and nil
// otherwise.
func (m *Manager) saveFallback(ctx context.Context, stored, fallback Stored) *Stored {
	stored.Fallback = &fallback
	if err := m.store.Save(ctx, stored); err != nil {
		m.logger.Error("save the temporary self-signed TLS certificate", slog.Any("error", err))
		return &fallback
	}
	return nil
}

// newSelfSigned generates a self-signed certificate for this host.
func (m *Manager) newSelfSigned() (Stored, *tls.Certificate, error) {
	names, ips := m.hosts()
	certPEM, keyPEM, err := Generate(names, ips, m.now())
	if err != nil {
		return Stored{}, nil, err
	}
	stored := Stored{CertificatePEM: string(certPEM), PrivateKeyPEM: string(keyPEM), SelfSigned: true}
	cert, err := parse(stored)
	if err != nil {
		return Stored{}, nil, fmt.Errorf("parse generated certificate: %w", err)
	}
	m.logger.Info("generated a self-signed TLS certificate",
		slog.Any("names", names),
		slog.Any("addresses", ips),
		slog.Time("expires", cert.Leaf.NotAfter),
	)
	return stored, cert, nil
}

// set starts serving next, unless the same certificate is already being
// served in the same way.
func (m *Manager) set(next *active) {
	if old := m.current.Load(); old == nil || !old.cert.Leaf.Equal(next.cert.Leaf) ||
		old.selfSigned != next.selfSigned || old.problem != next.problem ||
		!sameLeaf(old.fallback, next.fallback) || old.unsaved != next.unsaved {
		m.current.Store(next)
	}
}

func sameLeaf(a, b *tls.Certificate) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Leaf.Equal(b.Leaf)
}

func parse(s Stored) (*tls.Certificate, error) {
	if s.KeyError != nil {
		return nil, s.KeyError
	}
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
