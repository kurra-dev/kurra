package signingkeys

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

// MaxNotationCertBytes bounds the PEM ParseNotation reads, and
// MaxNotationCerts how many certificates one bundle may hold.
const (
	MaxNotationCertBytes = 64 << 10
	MaxNotationCerts     = 20
)

// ParseNotation reads one or more X.509 certificates as PEM, the form a Notary
// Project trust store holds them in, and returns each as a key of type
// notation: a certificate a Notation signature's chain must contain for the
// signature to be trusted. It may be a CA, an intermediate or a signing
// certificate itself; a chain is trusted from the certificate registered and
// up. All of them are registered or none.
//
// It refuses private key material, anything but a certificate, a certificate
// that has expired, and a key a Notation signature cannot be made with: RSA
// below 2048 bits, and any curve but P-256, P-384 and P-521. The fingerprint is
// the upper-case hex SHA-256 of the certificate's DER, which is how it is told
// from another; KeyID is its first 16 digits. The certificate's validity is
// kept as the key's, its not-before as its creation.
func ParseNotation(data []byte) ([]ParsedKey, error) {
	return parseNotationAt(data, time.Now())
}

func parseNotationAt(data []byte, now time.Time) ([]ParsedKey, error) {
	if len(data) > MaxNotationCertBytes {
		return nil, fmt.Errorf("%w: certificates are larger than %d bytes", ErrInvalidKey, MaxNotationCertBytes)
	}
	var out []ParsedKey
	seen := map[string]bool{}
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE":
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
			return nil, ErrPrivateKey
		default:
			return nil, fmt.Errorf("%w: expected CERTIFICATE blocks, got %q", ErrInvalidKey, block.Type)
		}
		if len(out) == MaxNotationCerts {
			return nil, fmt.Errorf("%w: more than %d certificates", ErrInvalidKey, MaxNotationCerts)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		pk, err := notationKey(cert, now)
		if err != nil {
			return nil, err
		}
		if seen[pk.Fingerprint] {
			return nil, fmt.Errorf("%w: the same certificate twice", ErrInvalidKey)
		}
		seen[pk.Fingerprint] = true
		out = append(out, pk)
	}
	if len(strings.TrimSpace(string(rest))) != 0 {
		return nil, fmt.Errorf("%w: expected only PEM encoded certificates", ErrInvalidKey)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: expected a PEM encoded certificate", ErrInvalidKey)
	}
	return out, nil
}

func notationKey(cert *x509.Certificate, now time.Time) (ParsedKey, error) {
	var algorithm string
	var bits int
	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if pub.N.BitLen() < minRSABits {
			return ParsedKey{}, fmt.Errorf("%w: RSA key is %d bits, the minimum is %d", ErrWeakKey, pub.N.BitLen(), minRSABits)
		}
		algorithm, bits = "rsa", pub.N.BitLen()
	case *ecdsa.PublicKey:
		switch pub.Curve {
		case elliptic.P256():
			algorithm, bits = "ecdsa-p256", 256
		case elliptic.P384():
			algorithm, bits = "ecdsa-p384", 384
		case elliptic.P521():
			algorithm, bits = "ecdsa-p521", 521
		default:
			return ParsedKey{}, fmt.Errorf("%w: ECDSA keys must be on P-256, P-384 or P-521", ErrWeakKey)
		}
	default:
		return ParsedKey{}, fmt.Errorf("%w: a Notation signature is made with an RSA or ECDSA key", ErrWeakKey)
	}
	if now.After(cert.NotAfter) {
		return ParsedKey{}, ErrKeyExpired
	}
	sum := sha256.Sum256(cert.Raw)
	fp := strings.ToUpper(hex.EncodeToString(sum[:]))
	notAfter := cert.NotAfter.UTC()
	return ParsedKey{
		KeyType:     KeyTypeNotation,
		Fingerprint: fp,
		KeyID:       fp[:16],
		Algorithm:   algorithm,
		Bits:        bits,
		CreatedAt:   cert.NotBefore.UTC(),
		ExpiresAt:   &notAfter,
		PublicKey:   string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})),
	}, nil
}

// NotationCertificates returns the certificates of the non-revoked notation
// keys in keys, and the registered key each came from. One whose PEM cannot be
// read is left out. Expiry is not checked here: a certificate that has expired
// since it was registered is for the verifier to judge, with the rest of the
// chain.
func NotationCertificates(keys []Key) (certs []*x509.Certificate, from []Key) {
	for _, k := range Active(keys, KeyTypeNotation) {
		block, _ := pem.Decode([]byte(k.PublicKey))
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		certs, from = append(certs, cert), append(from, k)
	}
	return certs, from
}
