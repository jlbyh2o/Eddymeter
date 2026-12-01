package tlscert

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/secrets"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// issued is a test certificate and its key.
type issued struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func (i issued) pem() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.cert.Raw})
}

func (i issued) pkcs8(t *testing.T) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(i.key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func ecKey(t *testing.T) crypto.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func rsaKey(t *testing.T, bits int) crypto.Signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func ed25519Key(t *testing.T) crypto.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var serial int64

// issue creates a certificate for key named name, signed by parent, or
// self-signed if parent is nil. CA certificates can sign others.
func issue(t *testing.T, name string, key crypto.Signer, parent *issued, ca bool, edit func(*x509.Certificate)) issued {
	t.Helper()
	serial++
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(serial),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             testNow.Add(-24 * time.Hour),
		NotAfter:              testNow.Add(90 * 24 * time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  ca,
	}
	if ca {
		tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature
	} else {
		tmpl.KeyUsage = x509.KeyUsageDigitalSignature
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.DNSNames = []string{name, "localhost"}
		tmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	if edit != nil {
		edit(tmpl)
	}
	parentCert, parentKey := tmpl, key
	if parent != nil {
		parentCert, parentKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parentCert, key.Public(), parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return issued{cert: cert, key: key}
}

// testPKI is a root, an intermediate, and a leaf for server.example.
type testPKI struct {
	root, intermediate, leaf issued
}

func newPKI(t *testing.T, leafKey crypto.Signer) testPKI {
	t.Helper()
	root := issue(t, "Test Root", ecKey(t), nil, true, nil)
	intermediate := issue(t, "Test Intermediate", ecKey(t), &root, true, nil)
	leaf := issue(t, "server.example", leafKey, &intermediate, false, nil)
	return testPKI{root: root, intermediate: intermediate, leaf: leaf}
}

func concat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func wantValidationError(t *testing.T, err error, field, contains string) {
	t.Helper()
	v, ok := errors.AsType[*ValidationError](err)
	if !ok {
		t.Fatalf("error = %v, want a ValidationError", err)
	}
	if v.Field != field || !strings.Contains(v.Message, contains) {
		t.Errorf("error = %s: %q, want %s containing %q", v.Field, v.Message, field, contains)
	}
}

func TestParseUploadKeyTypes(t *testing.T) {
	rsa2048 := rsaKey(t, 2048)
	ec := ecKey(t).(*ecdsa.PrivateKey)
	ed := ed25519Key(t)

	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsa2048.(*rsa.PrivateKey))})
	sec1DER, err := x509.MarshalECPrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	sec1 := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1DER})
	// What "openssl ecparam -genkey" writes: the curve, then the key.
	sec1WithParams := concat(
		pem.EncodeToMemory(&pem.Block{Type: "EC PARAMETERS", Bytes: []byte{0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}}),
		sec1)

	tests := []struct {
		name string
		key  crypto.Signer
		pem  func(issued) []byte
	}{
		{"RSA PKCS #1", rsa2048, func(issued) []byte { return pkcs1 }},
		{"RSA PKCS #8", rsa2048, func(i issued) []byte { return i.pkcs8(t) }},
		{"ECDSA SEC 1", ec, func(issued) []byte { return sec1 }},
		{"ECDSA SEC 1 with parameters", ec, func(issued) []byte { return sec1WithParams }},
		{"ECDSA PKCS #8", ec, func(i issued) []byte { return i.pkcs8(t) }},
		{"Ed25519 PKCS #8", ed, func(i issued) []byte { return i.pkcs8(t) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pki := newPKI(t, tt.key)
			stored, cert, err := ParseUpload(concat(pki.leaf.pem(), pki.intermediate.pem()), tt.pem(pki.leaf), testNow)
			if err != nil {
				t.Fatalf("ParseUpload: %v", err)
			}
			if stored.SelfSigned || !cert.Leaf.Equal(pki.leaf.cert) || len(cert.Certificate) != 2 {
				t.Errorf("stored %+v, %d certificates", stored, len(cert.Certificate))
			}
			// The stored form loads as the server will load it.
			reloaded, err := parse(stored)
			if err != nil {
				t.Fatalf("parse stored: %v", err)
			}
			if !reloaded.Leaf.Equal(pki.leaf.cert) || len(reloaded.Certificate) != 2 {
				t.Error("the stored certificate differs from the upload")
			}
		})
	}
}

func TestParseUploadMismatchedKey(t *testing.T) {
	pki := newPKI(t, ecKey(t))
	other := issued{key: ecKey(t)}
	_, _, err := ParseUpload(pki.leaf.pem(), other.pkcs8(t), testNow)
	wantValidationError(t, err, FieldPrivateKey, "doesn't match the certificate")

	_, _, err = ParseUpload(concat(pki.leaf.pem(), pki.intermediate.pem()), other.pkcs8(t), testNow)
	wantValidationError(t, err, FieldPrivateKey, "doesn't match any")

	// An RSA key for an ECDSA certificate.
	_, _, err = ParseUpload(pki.leaf.pem(), issued{key: rsaKey(t, 2048)}.pkcs8(t), testNow)
	wantValidationError(t, err, FieldPrivateKey, "doesn't match")
}

func TestParseUploadValidity(t *testing.T) {
	pki := newPKI(t, ecKey(t))
	certPEM, keyPEM := pki.leaf.pem(), pki.leaf.pkcs8(t)

	_, _, err := ParseUpload(certPEM, keyPEM, pki.leaf.cert.NotAfter.Add(time.Second))
	wantValidationError(t, err, FieldCertificate, "expired on")

	_, _, err = ParseUpload(certPEM, keyPEM, pki.leaf.cert.NotBefore.Add(-time.Second))
	wantValidationError(t, err, FieldCertificate, "isn't valid until")

	if _, _, err := ParseUpload(certPEM, keyPEM, pki.leaf.cert.NotAfter.Add(-time.Second)); err != nil {
		t.Errorf("a certificate about to expire was rejected: %v", err)
	}
}

func TestParseUploadChainOrder(t *testing.T) {
	pki := newPKI(t, ecKey(t))
	leaf, inter, root := pki.leaf.pem(), pki.intermediate.pem(), pki.root.pem()
	want := []*x509.Certificate{pki.leaf.cert, pki.intermediate.cert, pki.root.cert}

	for name, chain := range map[string][]byte{
		"in order":          concat(leaf, inter, root),
		"reversed":          concat(root, inter, leaf),
		"leaf last":         concat(inter, root, leaf),
		"text between them": concat([]byte("subject=CN=server.example\n"), leaf, []byte("\nissuer=...\n"), inter, root),
		"leaf repeated":     concat(leaf, leaf, inter, root),
	} {
		t.Run(name, func(t *testing.T) {
			stored, cert, err := ParseUpload(chain, pki.leaf.pkcs8(t), testNow)
			if err != nil {
				t.Fatalf("ParseUpload: %v", err)
			}
			if len(cert.Certificate) != len(want) {
				t.Fatalf("%d certificates, want %d", len(cert.Certificate), len(want))
			}
			for i, der := range cert.Certificate {
				if !bytes.Equal(der, want[i].Raw) {
					t.Errorf("certificate %d is out of order", i)
				}
			}
			if !strings.HasPrefix(stored.CertificatePEM, string(leaf)) {
				t.Error("the stored chain does not start with the leaf")
			}
		})
	}
}

func TestParseUploadBadChains(t *testing.T) {
	pki := newPKI(t, ecKey(t))
	keyPEM := pki.leaf.pkcs8(t)

	// A certificate that has nothing to do with the leaf.
	unrelated := issue(t, "Unrelated CA", ecKey(t), nil, true, nil)
	_, _, err := ParseUpload(concat(pki.leaf.pem(), unrelated.pem()), keyPEM, testNow)
	wantValidationError(t, err, FieldCertificate, "doesn't belong to the chain")

	// The intermediate is missing between the leaf and the root.
	_, _, err = ParseUpload(concat(pki.leaf.pem(), pki.root.pem()), keyPEM, testNow)
	wantValidationError(t, err, FieldCertificate, "doesn't belong to the chain")

	// Two intermediates that could each have signed the leaf.
	twin := issue(t, "Test Intermediate", pki.intermediate.key, &pki.root, true, nil)
	_, _, err = ParseUpload(concat(pki.leaf.pem(), pki.intermediate.pem(), twin.pem()), keyPEM, testNow)
	wantValidationError(t, err, FieldCertificate, "More than one certificate")

	// Certificates after a self-signed leaf.
	self := issue(t, "self.example", ecKey(t), nil, false, nil)
	_, _, err = ParseUpload(concat(self.pem(), pki.intermediate.pem()), self.pkcs8(t), testNow)
	wantValidationError(t, err, FieldCertificate, "self-signed")

	// A self-signed certificate on its own is fine.
	if _, _, err := ParseUpload(self.pem(), self.pkcs8(t), testNow); err != nil {
		t.Errorf("self-signed upload: %v", err)
	}
}

func TestParseUploadRejects(t *testing.T) {
	pki := newPKI(t, ecKey(t))
	certPEM, keyPEM := pki.leaf.pem(), pki.leaf.pkcs8(t)
	tooMany := certPEM
	for range maxChainLength {
		tooMany = concat(tooMany, issue(t, "extra", pki.leaf.key, nil, false, nil).pem())
	}

	tests := []struct {
		name            string
		cert, key       []byte
		field, contains string
	}{
		{"empty certificate", nil, keyPEM, FieldCertificate, "Paste a certificate"},
		{"empty key", certPEM, nil, FieldPrivateKey, "Paste a private key"},
		{"key in the certificate field", keyPEM, keyPEM, FieldCertificate, "private key field"},
		{"certificate in the key field", certPEM, certPEM, FieldPrivateKey, "certificate field"},
		{
			"PKCS #8 encrypted key", certPEM,
			pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{0x30, 0x00}}),
			FieldPrivateKey, "encrypted with a passphrase",
		},
		{
			"OpenSSL encrypted key", certPEM,
			pem.EncodeToMemory(&pem.Block{
				Type:    "RSA PRIVATE KEY",
				Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-256-CBC,00112233445566778899AABBCCDDEEFF"},
				Bytes:   []byte{1, 2, 3},
			}),
			FieldPrivateKey, "encrypted with a passphrase",
		},
		{"two keys", certPEM, concat(keyPEM, keyPEM), FieldPrivateKey, "only one"},
		{
			"truncated intermediate",
			concat(certPEM, pki.intermediate.pem()[:200], pki.root.pem()), keyPEM,
			FieldCertificate, "incomplete or damaged",
		},
		{"truncated certificate at the end", concat(certPEM, pki.intermediate.pem()[:200]), keyPEM, FieldCertificate, "incomplete or damaged"},
		{"truncated key", certPEM, keyPEM[:len(keyPEM)-20], FieldPrivateKey, "incomplete or damaged"},
		{"garbled certificate", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1, 2}}), keyPEM, FieldCertificate, "cannot be read"},
		{"garbled key", certPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1, 2}}), FieldPrivateKey, "cannot be read"},
		{"certificate too large", bytes.Repeat([]byte("x"), MaxCertificateBytes+1), keyPEM, FieldCertificate, "too large"},
		{"key too large", certPEM, bytes.Repeat([]byte("x"), MaxPrivateKeyBytes+1), FieldPrivateKey, "too large"},
		{"too many certificates", tooMany, keyPEM, FieldCertificate, "more than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ParseUpload(tt.cert, tt.key, testNow)
			wantValidationError(t, err, tt.field, tt.contains)
		})
	}
}

func TestParseUploadRejectsWeakAndClientCertificates(t *testing.T) {
	weak := issue(t, "weak.example", rsaKey(t, 1024), nil, false, nil)
	_, _, err := ParseUpload(weak.pem(), weak.pkcs8(t), testNow)
	wantValidationError(t, err, FieldPrivateKey, "at least 2048")

	client := issue(t, "client.example", ecKey(t), nil, false, func(c *x509.Certificate) {
		c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	})
	_, _, err = ParseUpload(client.pem(), client.pkcs8(t), testNow)
	wantValidationError(t, err, FieldCertificate, "isn't for web servers")
}

func TestUploadAndRevert(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	original := m.Info()
	if !original.SelfSigned || original.ChainLength != 1 {
		t.Fatalf("initial info = %+v", original)
	}

	pki := newPKI(t, ecKey(t))
	info, err := m.Upload(ctx, concat(pki.intermediate.pem(), pki.leaf.pem()), pki.leaf.pkcs8(t))
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if info.SelfSigned || info.Subject != "CN=server.example" || info.Issuer != "CN=Test Intermediate" ||
		info.ChainLength != 2 || info.ExpiresSoon || info.Expired {
		t.Errorf("uploaded info = %+v", info)
	}
	if strings.Join(info.DNSNames, ",") != "server.example,localhost" || strings.Join(info.IPAddresses, ",") != "127.0.0.1" {
		t.Errorf("SANs = %v %v", info.DNSNames, info.IPAddresses)
	}
	if len(info.FingerprintSHA256) != 95 || info.FingerprintSHA256 == original.FingerprintSHA256 {
		t.Errorf("fingerprint = %q", info.FingerprintSHA256)
	}
	if store.stored.SelfSigned || store.stored.Fallback == nil || !store.stored.Fallback.SelfSigned {
		t.Fatalf("stored = %+v; want the upload with the self-signed certificate as its fallback", store.stored)
	}

	// A second upload keeps the original self-signed certificate.
	if _, err := m.Upload(ctx, concat(pki.leaf.pem(), pki.intermediate.pem()), pki.leaf.pkcs8(t)); err != nil {
		t.Fatal(err)
	}
	if store.stored.Fallback == nil || store.stored.Fallback.CertificatePEM == "" {
		t.Fatal("a second upload lost the self-signed certificate")
	}

	// Validation errors leave everything as it was.
	saves := store.saves
	if _, err := m.Upload(ctx, pki.leaf.pem(), issued{key: ecKey(t)}.pkcs8(t)); err == nil {
		t.Fatal("a mismatched key was accepted")
	}
	if store.saves != saves || m.Info().SelfSigned {
		t.Error("a rejected upload changed the certificate")
	}

	// Revert brings back the self-signed certificate browsers already know.
	reverted, err := m.RevertToSelfSigned(ctx)
	if err != nil {
		t.Fatalf("RevertToSelfSigned: %v", err)
	}
	if !reverted.SelfSigned || reverted.FingerprintSHA256 != original.FingerprintSHA256 {
		t.Errorf("reverted to %+v, want the original self-signed certificate", reverted)
	}
	if !store.stored.SelfSigned || store.stored.Fallback != nil {
		t.Errorf("stored after revert = %+v", store.stored)
	}

	// Reverting again changes nothing.
	saves = store.saves
	if again, err := m.RevertToSelfSigned(ctx); err != nil || again.FingerprintSHA256 != original.FingerprintSHA256 || store.saves != saves {
		t.Errorf("second revert = %+v, %v", again, err)
	}
}

func TestRevertGeneratesWhenFallbackIsOld(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	original := m.Info()

	// An uploaded certificate valid for longer than the self-signed one.
	key := ecKey(t)
	long := issue(t, "long.example", key, nil, false, func(c *x509.Certificate) {
		c.NotAfter = testNow.Add(2 * Validity)
	})
	if _, err := m.Upload(ctx, long.pem(), long.pkcs8(t)); err != nil {
		t.Fatal(err)
	}
	now = original.NotAfter.Add(-RenewBefore + time.Hour)
	reverted, err := m.RevertToSelfSigned(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reverted.SelfSigned || reverted.FingerprintSHA256 == original.FingerprintSHA256 || !reverted.NotAfter.After(original.NotAfter) {
		t.Errorf("reverted to %+v; want a new self-signed certificate", reverted)
	}
}

func TestInfoExpiry(t *testing.T) {
	ctx := context.Background()
	now := testNow
	m := newTestManager(&memoryStore{}, &now)
	pki := newPKI(t, ecKey(t))
	if _, err := m.Upload(ctx, pki.leaf.pem(), pki.leaf.pkcs8(t)); err != nil {
		t.Fatal(err)
	}
	notAfter := pki.leaf.cert.NotAfter

	now = notAfter.Add(-RenewBefore - time.Hour)
	if info := m.Info(); info.ExpiresSoon || info.Expired {
		t.Errorf("31 days before expiry: %+v", info)
	}
	now = notAfter.Add(-RenewBefore + time.Hour)
	if info := m.Info(); !info.ExpiresSoon || info.Expired {
		t.Errorf("29 days before expiry: %+v", info)
	}
	// An uploaded certificate can expire while it is in use.
	now = notAfter.Add(time.Hour)
	if err := m.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if info := m.Info(); !info.ExpiresSoon || !info.Expired || info.SelfSigned {
		t.Errorf("after expiry: %+v", info)
	}
}

func TestUnusableUploadServesFallback(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	original := m.Info()
	pki := newPKI(t, ecKey(t))
	if _, err := m.Upload(ctx, pki.leaf.pem(), pki.leaf.pkcs8(t)); err != nil {
		t.Fatal(err)
	}

	// As if the encryption key were replaced: the key cannot be read.
	store.stored.PrivateKeyPEM = ""
	store.stored.KeyError = errors.New("the private key cannot be decrypted")
	m2 := newTestManager(store, &now)
	if err := m2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	info := m2.Info()
	if !info.SelfSigned || info.FingerprintSHA256 != original.FingerprintSHA256 || !strings.Contains(info.Problem, "cannot be decrypted") {
		t.Errorf("info = %+v; want the earlier self-signed certificate and the problem", info)
	}
	if store.stored.SelfSigned || store.stored.CertificatePEM == "" {
		t.Error("the uploaded certificate was overwritten")
	}
}

// echoServer accepts TLS connections on ln and echoes what it reads.
func echoServer(t *testing.T, ln net.Listener) {
	t.Helper()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
}

func dialLeaf(t *testing.T, addr string) (*tls.Conn, *x509.Certificate) {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		InsecureSkipVerify: true, // The test checks which certificate is served.
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	return conn, conn.ConnectionState().PeerCertificates[0]
}

func echo(t *testing.T, conn *tls.Conn, msg string) {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != msg {
		t.Fatalf("read %q, %v; want %q", buf, err, msg)
	}
}

func TestLiveSwap(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	m := newTestManager(&memoryStore{}, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	selfSigned := m.Leaf()

	ln, err := tls.Listen("tcp", "127.0.0.1:0", m.TLSConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	echoServer(t, ln)
	addr := ln.Addr().String()

	before, leaf := dialLeaf(t, addr)
	defer func() { _ = before.Close() }()
	if !leaf.Equal(selfSigned) {
		t.Fatal("not serving the self-signed certificate")
	}
	echo(t, before, "one")

	// Upload a certificate from a CA the client trusts.
	root := issue(t, "Swap Root", ecKey(t), nil, true, func(c *x509.Certificate) {
		c.NotBefore, c.NotAfter = now.Add(-time.Hour), now.Add(24*time.Hour)
	})
	uploaded := issue(t, "localhost", ed25519Key(t), &root, false, func(c *x509.Certificate) {
		c.NotBefore, c.NotAfter = now.Add(-time.Hour), now.Add(24*time.Hour)
	})
	if _, err := m.Upload(ctx, uploaded.pem(), uploaded.pkcs8(t)); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	// New handshakes get the uploaded certificate, and it verifies.
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	after, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("Dial after upload: %v", err)
	}
	defer func() { _ = after.Close() }()
	if !after.ConnectionState().PeerCertificates[0].Equal(uploaded.cert) {
		t.Error("a new connection did not get the uploaded certificate")
	}
	echo(t, after, "two")

	// The connection opened before the upload still works.
	echo(t, before, "three")

	if _, err := m.RevertToSelfSigned(ctx); err != nil {
		t.Fatal(err)
	}
	reverted, leaf := dialLeaf(t, addr)
	defer func() { _ = reverted.Close() }()
	if !leaf.Equal(selfSigned) {
		t.Error("a new connection after reverting did not get the self-signed certificate")
	}
	echo(t, after, "four")
}

func testBox(t *testing.T, fill byte) *secrets.Box {
	t.Helper()
	box, err := secrets.NewBox(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestPostgresStoreEncryptsKeys(t *testing.T) {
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
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM settings WHERE key = $1", SettingsKey) })
	rawValue := func() string {
		var raw string
		if err := pool.QueryRow(ctx, "SELECT value::text FROM settings WHERE key = $1", SettingsKey).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// A plaintext key from an earlier version is encrypted on load.
	certPEM, keyPEM, err := Generate([]string{"legacy.example"}, nil, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, jsonb_build_object('certificate', $2::text, 'private_key', $3::text, 'self_signed', true), now())
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		SettingsKey, string(certPEM), string(keyPEM)); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStore(pool, testBox(t, 1))
	legacy, ok, err := store.Load(ctx)
	if err != nil || !ok || legacy.PrivateKeyPEM != string(keyPEM) || !legacy.SelfSigned {
		t.Fatalf("Load legacy = %+v, %v, %v", legacy, ok, err)
	}
	if strings.Contains(rawValue(), "PRIVATE KEY") {
		t.Error("the legacy key is still stored in plaintext")
	}

	// An upload and its fallback are both encrypted.
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	pki := newPKI(t, ecKey(t))
	if _, err := m.Upload(ctx, pki.leaf.pem(), pki.leaf.pkcs8(t)); err != nil {
		t.Fatal(err)
	}
	if raw := rawValue(); strings.Contains(raw, "PRIVATE KEY") || !strings.Contains(raw, "sealed_private_key") {
		t.Errorf("stored value is not encrypted: %s", raw)
	}
	loaded, _, err := store.Load(ctx)
	if err != nil || loaded.SelfSigned || loaded.Fallback == nil || loaded.Fallback.PrivateKeyPEM != string(keyPEM) {
		t.Fatalf("Load = %+v, %v", loaded, err)
	}
	if _, err := parse(loaded); err != nil {
		t.Errorf("the loaded upload cannot be used: %v", err)
	}

	// With another encryption key, the upload is kept but not served.
	other := NewPostgresStore(pool, testBox(t, 2))
	m2 := newTestManager(other, &now)
	if err := m2.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if info := m2.Info(); !info.SelfSigned || !strings.Contains(info.Problem, "cannot be decrypted") {
		t.Errorf("info with the wrong key = %+v", info)
	}
	kept, _, _ := store.Load(ctx)
	if kept.SelfSigned || kept.KeyError != nil {
		t.Error("the uploaded certificate was overwritten")
	}
	// The fallback, which only can't be decrypted, is kept for when the
	// encryption key is restored.
	if kept.Fallback == nil || kept.Fallback.PrivateKeyPEM != string(keyPEM) {
		t.Error("the self-signed fallback was replaced")
	}
}

func TestServesFallbackToClientsThatCannotUseTheUpload(t *testing.T) {
	ctx := context.Background()
	now := testNow
	m := newTestManager(&memoryStore{}, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	selfSigned := m.Leaf()
	uploaded := issue(t, "ed.example", ed25519Key(t), nil, false, nil)
	if _, err := m.Upload(ctx, uploaded.pem(), uploaded.pkcs8(t)); err != nil {
		t.Fatal(err)
	}

	hello := func(schemes ...tls.SignatureScheme) *tls.ClientHelloInfo {
		return &tls.ClientHelloInfo{
			SupportedVersions: []uint16{tls.VersionTLS13},
			CipherSuites:      []uint16{tls.TLS_AES_128_GCM_SHA256},
			SupportedCurves:   []tls.CurveID{tls.X25519, tls.CurveP256},
			SignatureSchemes:  schemes,
		}
	}
	for name, tt := range map[string]struct {
		hello *tls.ClientHelloInfo
		want  *x509.Certificate
	}{
		"supports Ed25519":         {hello(tls.Ed25519, tls.ECDSAWithP256AndSHA256), uploaded.cert},
		"does not support Ed25519": {hello(tls.ECDSAWithP256AndSHA256, tls.PSSWithSHA256), selfSigned},
		"supports neither":         {hello(tls.PSSWithSHA256), uploaded.cert},
	} {
		cert, err := m.GetCertificate(tt.hello)
		if err != nil {
			t.Fatal(err)
		}
		if !cert.Leaf.Equal(tt.want) {
			t.Errorf("%s: served %s", name, cert.Leaf.Subject)
		}
	}
}

// An upload whose key cannot be decrypted, with no fallback, is served the
// same temporary certificate on every restart.
func TestUndecryptableUploadKeepsTemporaryCertificate(t *testing.T) {
	ctx := context.Background()
	pki := newPKI(t, ecKey(t))
	store := &memoryStore{stored: &Stored{
		CertificatePEM: string(pki.leaf.pem()),
		KeyError:       errors.New("the private key cannot be decrypted"),
	}}
	now := testNow
	var fingerprints []string
	for range 2 {
		m := newTestManager(store, &now)
		if err := m.Init(ctx); err != nil {
			t.Fatal(err)
		}
		info := m.Info()
		if !info.SelfSigned || !strings.Contains(info.Problem, "cannot be decrypted") {
			t.Fatalf("info = %+v; want a temporary certificate and the problem", info)
		}
		fingerprints = append(fingerprints, info.FingerprintSHA256)
	}
	if fingerprints[0] != fingerprints[1] {
		t.Errorf("restarts served different certificates: %v", fingerprints)
	}
	if store.stored.SelfSigned || store.stored.CertificatePEM != string(pki.leaf.pem()) || store.stored.KeyError == nil {
		t.Error("the uploaded certificate was overwritten")
	}
}

func TestPostgresUndecryptableUploadKeepsTemporaryCertificate(t *testing.T) {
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
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM settings WHERE key = $1", SettingsKey) })

	// An upload with no fallback, saved with one encryption key.
	pki := newPKI(t, ecKey(t))
	keyPEM := string(pki.leaf.pkcs8(t))
	original := NewPostgresStore(pool, testBox(t, 1))
	if err := original.Save(ctx, Stored{CertificatePEM: string(pki.leaf.pem()), PrivateKeyPEM: keyPEM}); err != nil {
		t.Fatal(err)
	}

	// Restarted twice with another key, the same certificate is served.
	other := NewPostgresStore(pool, testBox(t, 2))
	now := testNow
	var fingerprints []string
	for range 2 {
		m := newTestManager(other, &now)
		if err := m.Init(ctx); err != nil {
			t.Fatal(err)
		}
		info := m.Info()
		if !info.SelfSigned || !strings.Contains(info.Problem, "cannot be decrypted") {
			t.Fatalf("info = %+v; want a temporary certificate and the problem", info)
		}
		fingerprints = append(fingerprints, info.FingerprintSHA256)
	}
	if fingerprints[0] != fingerprints[1] {
		t.Errorf("restarts served different certificates: %v", fingerprints)
	}

	// The upload is kept, and its key still decrypts with the original key.
	kept, _, err := original.Load(ctx)
	if err != nil || kept.SelfSigned || kept.KeyError != nil || kept.PrivateKeyPEM != keyPEM {
		t.Errorf("the uploaded certificate was not kept: %+v, %v", kept, err)
	}
	if kept.Fallback == nil {
		t.Error("the temporary certificate was not saved as the fallback")
	}
}

// A temporary certificate that could not be saved is saved on a later check.
func TestTemporaryCertificateIsSavedAfterAFailedSave(t *testing.T) {
	ctx := context.Background()
	pki := newPKI(t, ecKey(t))
	store := &memoryStore{
		stored: &Stored{
			CertificatePEM: string(pki.leaf.pem()),
			KeyError:       errors.New("the private key cannot be decrypted"),
		},
		failSave: errors.New("database unavailable"),
	}
	now := testNow
	m := newTestManager(store, &now)
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init with a failing save: %v", err)
	}
	temporary := m.Leaf()
	if temporary == nil || m.Info().Problem == "" {
		t.Fatalf("info = %+v; want a temporary certificate and the problem", m.Info())
	}

	store.failSave = nil
	if err := m.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !m.Leaf().Equal(temporary) {
		t.Error("a periodic check replaced the temporary certificate")
	}
	if store.stored.Fallback == nil {
		t.Fatal("the temporary certificate was not saved")
	}
	if saved, err := parse(*store.stored.Fallback); err != nil || !saved.Leaf.Equal(temporary) {
		t.Errorf("the saved fallback is not the certificate being served: %v", err)
	}
	if err := m.refresh(ctx); err != nil || store.saves != 1 {
		t.Errorf("refresh = %v, saves = %d; want the fallback saved once", err, store.saves)
	}
}
