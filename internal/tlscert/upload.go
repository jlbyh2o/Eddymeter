package tlscert

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"slices"
	"time"
)

// Limits on an uploaded certificate and key.
const (
	// MaxCertificateBytes is the largest certificate chain accepted, in PEM
	// form. A typical chain is under 10 KiB.
	MaxCertificateBytes = 32 << 10
	// MaxPrivateKeyBytes is the largest private key accepted, in PEM form.
	MaxPrivateKeyBytes = 16 << 10
	// maxChainLength is the most certificates accepted in one chain.
	maxChainLength = 10
	// minRSABits is the smallest RSA key accepted; browsers reject smaller
	// ones.
	minRSABits = 2048
)

// Fields of a ValidationError.
const (
	FieldCertificate = "certificate"
	FieldPrivateKey  = "private_key"
)

// ValidationError reports an uploaded certificate or key that cannot be
// used. Field is FieldCertificate or FieldPrivateKey; Message is meant for
// the admin who uploaded it.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func certError(format string, args ...any) error {
	return &ValidationError{Field: FieldCertificate, Message: fmt.Sprintf(format, args...)}
}

func keyError(format string, args ...any) error {
	return &ValidationError{Field: FieldPrivateKey, Message: fmt.Sprintf(format, args...)}
}

// ParseUpload checks a PEM certificate chain and private key that an admin
// uploaded and returns them ready to store and serve.
//
// The private key may be RSA, ECDSA, or Ed25519, in PKCS #1, PKCS #8, or
// SEC 1 form, and must not be encrypted. The chain must contain the leaf
// certificate that matches the key, which must be valid at now, and may
// contain intermediate certificates. The certificates may be in any order
// as long as each one signs the one before it in exactly one way; they are
// stored leaf first. Errors are *ValidationError.
func ParseUpload(certPEM, keyPEM []byte, now time.Time) (Stored, *tls.Certificate, error) {
	if len(certPEM) > MaxCertificateBytes {
		return Stored{}, nil, certError("The certificate is too large; the limit is %d KiB.", MaxCertificateBytes>>10)
	}
	if len(keyPEM) > MaxPrivateKeyBytes {
		return Stored{}, nil, keyError("The private key is too large; the limit is %d KiB.", MaxPrivateKeyBytes>>10)
	}

	certs, err := parseCertificates(certPEM)
	if err != nil {
		return Stored{}, nil, err
	}
	key, keyDER, err := parsePrivateKey(keyPEM)
	if err != nil {
		return Stored{}, nil, err
	}

	leafIndex := slices.IndexFunc(certs, func(c *x509.Certificate) bool { return keyMatches(c, key) })
	if leafIndex < 0 {
		if len(certs) == 1 {
			return Stored{}, nil, keyError("The private key doesn't match the certificate.")
		}
		return Stored{}, nil, keyError("The private key doesn't match any of the certificates.")
	}
	leaf := certs[leafIndex]
	if now.Before(leaf.NotBefore) {
		return Stored{}, nil, certError("The certificate isn't valid until %s.", leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(leaf.NotAfter) {
		return Stored{}, nil, certError("The certificate expired on %s.", leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	if len(leaf.ExtKeyUsage) > 0 &&
		!slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) &&
		!slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return Stored{}, nil, certError("The certificate isn't for web servers: its extended key usage doesn't include TLS server authentication.")
	}

	chain, err := orderChain(leaf, slices.Delete(slices.Clone(certs), leafIndex, leafIndex+1))
	if err != nil {
		return Stored{}, nil, err
	}

	var chainPEM bytes.Buffer
	cert := &tls.Certificate{PrivateKey: key, Leaf: leaf}
	for _, c := range chain {
		cert.Certificate = append(cert.Certificate, c.Raw)
		_ = pem.Encode(&chainPEM, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	stored := Stored{
		CertificatePEM: chainPEM.String(),
		PrivateKeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}
	// The same check the server makes when it loads the stored pair, so an
	// upload is never accepted that would fail later.
	if _, err := parse(stored); err != nil {
		return Stored{}, nil, keyError("The certificate and key cannot be used: %v.", err)
	}
	return stored, cert, nil
}

// CheckPair checks that a stored certificate chain and private key, such as
// ones from a configuration backup, can be served. Unlike ParseUpload it
// doesn't check that the certificate is valid now: an expired certificate
// is stored anyway, and the Manager serves a self-signed one instead and
// tells admins why.
func CheckPair(certPEM, keyPEM string) error {
	_, err := parse(Stored{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM})
	return err
}

// decodePEM returns every PEM block in data. It fails if a block is
// incomplete or damaged, which pem.Decode would otherwise skip silently.
func decodePEM(data []byte) ([]*pem.Block, bool) {
	var blocks []*pem.Block
	for rest := data; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		blocks = append(blocks, block)
	}
	return blocks, bytes.Count(data, []byte("-----BEGIN ")) == len(blocks)
}

// parseCertificates reads every CERTIFICATE block in data, leaving out
// repeats.
func parseCertificates(data []byte) ([]*x509.Certificate, error) {
	blocks, complete := decodePEM(data)
	if !complete {
		return nil, certError("A certificate is incomplete or damaged. Check that each one has its BEGIN and END lines.")
	}
	var certs []*x509.Certificate
	for _, block := range blocks {
		switch block.Type {
		case "CERTIFICATE":
		case "TRUSTED CERTIFICATE":
			return nil, certError("Use a plain PEM certificate (BEGIN CERTIFICATE), not an OpenSSL trusted certificate.")
		default:
			if isKeyBlock(block.Type) {
				return nil, certError("This field holds a private key. Paste it in the private key field instead.")
			}
			return nil, certError("Unexpected %q block; the certificate field takes only PEM certificates.", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, certError("Certificate %d cannot be read: %v.", len(certs)+1, err)
		}
		// For example, the certificate followed by a "full chain" file
		// that starts with it again.
		if slices.ContainsFunc(certs, c.Equal) {
			continue
		}
		certs = append(certs, c)
		if len(certs) > maxChainLength {
			return nil, certError("The chain has more than %d certificates.", maxChainLength)
		}
	}
	if len(certs) == 0 {
		return nil, certError("Paste a certificate in PEM form, starting with -----BEGIN CERTIFICATE-----.")
	}
	return certs, nil
}

func isKeyBlock(blockType string) bool {
	switch blockType {
	case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
		return true
	}
	return false
}

// parsePrivateKey reads the one private key in data and returns it with its
// PKCS #8 encoding.
func parsePrivateKey(data []byte) (crypto.Signer, []byte, error) {
	blocks, complete := decodePEM(data)
	if !complete {
		return nil, nil, keyError("The private key is incomplete or damaged. Check that it has its BEGIN and END lines.")
	}
	var found *pem.Block
	for _, block := range blocks {
		switch {
		case block.Type == "EC PARAMETERS":
			// OpenSSL writes the curve name before an EC key; the key
			// repeats it.
			continue
		case block.Type == "ENCRYPTED PRIVATE KEY", block.Headers["Proc-Type"] == "4,ENCRYPTED":
			return nil, nil, keyError("The private key is encrypted with a passphrase. Decrypt it first, for example with \"openssl pkey -in key.pem -out key-decrypted.pem\".")
		case block.Type == "CERTIFICATE":
			return nil, nil, keyError("This field holds a certificate. Paste it in the certificate field instead.")
		case !isKeyBlock(block.Type):
			return nil, nil, keyError("Unexpected %q block; paste a PEM private key.", block.Type)
		case found != nil:
			return nil, nil, keyError("Paste only one private key.")
		}
		found = block
	}
	if found == nil {
		return nil, nil, keyError("Paste a private key in PEM form, starting with -----BEGIN PRIVATE KEY-----.")
	}

	var (
		parsed any
		err    error
	)
	switch found.Type {
	case "RSA PRIVATE KEY":
		parsed, err = x509.ParsePKCS1PrivateKey(found.Bytes)
	case "EC PRIVATE KEY":
		parsed, err = x509.ParseECPrivateKey(found.Bytes)
	default:
		parsed, err = x509.ParsePKCS8PrivateKey(found.Bytes)
	}
	if err != nil {
		return nil, nil, keyError("The private key cannot be read: %v.", err)
	}

	var key crypto.Signer
	switch k := parsed.(type) {
	case *rsa.PrivateKey:
		if bits := k.N.BitLen(); bits < minRSABits {
			return nil, nil, keyError("The RSA key has %d bits; use at least %d.", bits, minRSABits)
		}
		key = k
	case *ecdsa.PrivateKey:
		key = k
	case ed25519.PrivateKey:
		key = k
	default:
		return nil, nil, keyError("Unsupported key type %T; use an RSA, ECDSA, or Ed25519 key.", parsed)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, keyError("The private key cannot be used: %v.", err)
	}
	return key, der, nil
}

// keyMatches reports whether key is the private key for c.
func keyMatches(c *x509.Certificate, key crypto.Signer) bool {
	pub, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
	return ok && pub.Equal(c.PublicKey)
}

// orderChain returns leaf followed by others in signing order: each
// certificate is signed by the next. It fails if a certificate does not
// belong to the chain, or if more than one could sign the same certificate.
func orderChain(leaf *x509.Certificate, others []*x509.Certificate) ([]*x509.Certificate, error) {
	chain := []*x509.Certificate{leaf}
	for len(others) > 0 {
		last := chain[len(chain)-1]
		if isSelfSigned(last) {
			return nil, certError("%s is self-signed, so the other certificates don't belong in its chain; remove them.", describe(last))
		}
		var issuers []int
		for i, c := range others {
			if bytes.Equal(last.RawIssuer, c.RawSubject) && last.CheckSignatureFrom(c) == nil {
				issuers = append(issuers, i)
			}
		}
		switch len(issuers) {
		case 0:
			return nil, certError("%s doesn't belong to the chain: it didn't sign %s, and nothing else in the chain did. Include the intermediate certificates that link them, or remove it.",
				describe(others[0]), describe(last))
		case 1:
			chain = append(chain, others[issuers[0]])
			others = slices.Delete(others, issuers[0], issuers[0]+1)
		default:
			return nil, certError("More than one certificate in the chain could have signed %s; remove the extra ones.", describe(last))
		}
	}
	return chain, nil
}

func isSelfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) &&
		c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

func describe(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return fmt.Sprintf("%q", c.Subject.CommonName)
	}
	return fmt.Sprintf("%q", c.Subject.String())
}
