package tlscert

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

type memoryStore struct {
	mu     sync.Mutex
	stored *Stored
	saves  int
	// failSave, if set, is returned by Save.
	failSave error
}

func (m *memoryStore) Load(context.Context) (Stored, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stored == nil {
		return Stored{}, false, nil
	}
	return *m.stored, true, nil
}

func (m *memoryStore) Save(_ context.Context, s Stored) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSave != nil {
		return m.failSave
	}
	m.stored = &s
	m.saves++
	return nil
}

var testNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func newTestManager(store Store, now *time.Time) *Manager {
	m := NewManager(store, slog.New(slog.DiscardHandler))
	m.now = func() time.Time { return *now }
	m.hosts = func() ([]string, []net.IP) {
		return []string{"flowalyzer.example", "localhost"}, []net.IP{net.ParseIP("192.0.2.5"), net.ParseIP("::1")}
	}
	return m
}

func TestGenerate(t *testing.T) {
	certPEM, keyPEM, err := Generate([]string{"host.example"}, []net.IP{net.ParseIP("192.0.2.1")}, testNow)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	leaf := pair.Leaf
	if _, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok {
		t.Errorf("public key is %T, want ECDSA", leaf.PublicKey)
	}
	if leaf.Subject.CommonName != "host.example" {
		t.Errorf("CommonName = %q", leaf.Subject.CommonName)
	}
	if !leaf.NotAfter.Equal(testNow.Add(Validity).Truncate(time.Second)) || !leaf.NotBefore.Before(testNow) {
		t.Errorf("validity %v to %v", leaf.NotBefore, leaf.NotAfter)
	}
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth || leaf.IsCA {
		t.Errorf("unexpected key usage: ext %v, CA %v", leaf.ExtKeyUsage, leaf.IsCA)
	}
	if err := leaf.VerifyHostname("host.example"); err != nil {
		t.Errorf("VerifyHostname(name): %v", err)
	}
	if err := leaf.VerifyHostname("192.0.2.1"); err != nil {
		t.Errorf("VerifyHostname(IP): %v", err)
	}
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		t.Errorf("certificate is not self-signed: %v", err)
	}
}

func TestLocalNamesIncludesLoopback(t *testing.T) {
	names, ips := localNames()
	if len(names) == 0 || names[len(names)-1] != "localhost" {
		t.Errorf("names = %v, want localhost last", names)
	}
	var v4, v6 bool
	for _, ip := range ips {
		v4 = v4 || ip.Equal(net.IPv4(127, 0, 0, 1))
		v6 = v6 || ip.Equal(net.IPv6loopback)
		if ip.IsLinkLocalUnicast() {
			t.Errorf("link-local address %v included", ip)
		}
	}
	if !v4 || !v6 {
		t.Errorf("ips = %v, want both loopback addresses", ips)
	}
}

func TestInitGeneratesAndStores(t *testing.T) {
	store := &memoryStore{}
	now := testNow
	m := newTestManager(store, &now)
	if _, err := m.GetCertificate(nil); err == nil {
		t.Error("GetCertificate before Init succeeded")
	}
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if store.saves != 1 || !store.stored.SelfSigned {
		t.Fatalf("saves = %d, stored = %+v; want one self-signed certificate", store.saves, store.stored)
	}
	cert, err := m.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if err := cert.Leaf.VerifyHostname("flowalyzer.example"); err != nil {
		t.Errorf("certificate is not for the host: %v", err)
	}

	// A second manager, as after a restart, reuses the stored certificate.
	m2 := newTestManager(store, &now)
	if err := m2.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 || !m2.Leaf().Equal(m.Leaf()) {
		t.Error("restart did not reuse the stored certificate")
	}
}

func TestRenewsSelfSignedNearExpiry(t *testing.T) {
	store := &memoryStore{}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := m.Leaf()

	now = first.NotAfter.Add(-RenewBefore - time.Hour)
	if err := m.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !m.Leaf().Equal(first) {
		t.Error("renewed a certificate that is not near expiry")
	}

	now = first.NotAfter.Add(-RenewBefore + time.Hour)
	if err := m.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.Leaf().Equal(first) || store.saves != 2 {
		t.Error("did not renew a self-signed certificate near expiry")
	}
	if !m.Leaf().NotAfter.After(first.NotAfter) {
		t.Error("the renewed certificate does not expire later")
	}
}

func TestKeepsUploadedCertificateNearExpiry(t *testing.T) {
	certPEM, keyPEM, err := Generate([]string{"uploaded.example"}, nil, testNow)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{stored: &Stored{CertificatePEM: string(certPEM), PrivateKeyPEM: string(keyPEM)}}
	now := testNow.Add(Validity - time.Hour)
	m := newTestManager(store, &now)
	if err := m.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.saves != 0 || m.Leaf().Subject.CommonName != "uploaded.example" {
		t.Error("replaced an uploaded certificate")
	}
}

func TestReplacesUnusableCertificate(t *testing.T) {
	store := &memoryStore{stored: &Stored{CertificatePEM: "garbage", PrivateKeyPEM: "garbage", SelfSigned: true}}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 || m.Leaf() == nil {
		t.Error("did not replace an unusable certificate")
	}
}

func TestKeepsUnusableUploadedCertificate(t *testing.T) {
	uploaded := Stored{CertificatePEM: "-----BEGIN CERTIFICATE-----\ntruncated", PrivateKeyPEM: "key"}
	store := &memoryStore{stored: &uploaded}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	kept := *store.stored
	if kept.SelfSigned || kept.CertificatePEM != uploaded.CertificatePEM || kept.PrivateKeyPEM != uploaded.PrivateKeyPEM {
		t.Error("overwrote an uploaded certificate")
	}
	temporary := m.Leaf()
	if temporary == nil {
		t.Fatal("no temporary certificate is being served")
	}
	if kept.Fallback == nil {
		t.Fatal("the temporary certificate was not saved as the fallback")
	}
	if saved, err := parse(*kept.Fallback); err != nil || !saved.Leaf.Equal(temporary) {
		t.Errorf("the saved fallback is not the certificate being served: %v", err)
	}
	if err := m.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !m.Leaf().Equal(temporary) {
		t.Error("a periodic check replaced the temporary certificate")
	}

	// A restart serves the same temporary certificate.
	m2 := newTestManager(store, &now)
	if err := m2.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !m2.Leaf().Equal(temporary) || m2.Info().Problem == "" {
		t.Errorf("after a restart: %+v; want the same temporary certificate and the problem", m2.Info())
	}
	if store.saves != 1 {
		t.Errorf("saves = %d, want 1", store.saves)
	}
}

func TestServesTLS(t *testing.T) {
	now := time.Now()
	m := newTestManager(&memoryStore{}, &now)
	if err := m.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", m.TLSConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			_ = conn.(*tls.Conn).Handshake()
			_ = conn.Close()
		}
	}()

	pool := x509.NewCertPool()
	pool.AddCert(m.Leaf())
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	_ = conn.Close()
}

func TestPostgresStore(t *testing.T) {
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM settings WHERE key = $1", SettingsKey); err != nil {
		t.Fatal(err)
	}

	store := NewPostgresStore(pool, testBox(t, 1))
	if _, ok, err := store.Load(ctx); err != nil || ok {
		t.Fatalf("Load on an empty table = %v, %v", ok, err)
	}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	stored, ok, err := store.Load(ctx)
	if err != nil || !ok || !stored.SelfSigned || stored.CertificatePEM == "" || stored.PrivateKeyPEM == "" {
		t.Fatalf("Load = %+v, %v, %v", stored, ok, err)
	}

	now = m.Leaf().NotAfter.Add(-time.Hour)
	if err := m.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	renewed, _, _ := store.Load(ctx)
	if renewed.CertificatePEM == stored.CertificatePEM {
		t.Error("renewal did not update the stored certificate")
	}

	if _, err := pool.Exec(ctx, `UPDATE settings SET value = '"not an object"' WHERE key = $1`, SettingsKey); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(ctx); err != nil {
		t.Fatalf("refresh with a malformed stored value: %v", err)
	}
	if fixed, ok, _ := store.Load(ctx); !ok || fixed.CertificatePEM == "" {
		t.Error("a malformed stored value was not replaced")
	}
}
