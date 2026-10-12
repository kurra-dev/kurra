package signingkeys

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // apk-tools v2 signs indexes with SHA-1 (.SIGN.RSA.)
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

// MaxRSAKeyBytes bounds the PEM Parse reads for an RSA key.
const MaxRSAKeyBytes = 16 << 10

// ParseRSA reads one RSA public key as PEM ("PUBLIC KEY" PKIX or "RSA PUBLIC
// KEY" PKCS#1) and returns it canonicalized to PKIX. It refuses private key
// material, any other key type, and RSA below 2048 bits. The fingerprint is
// the upper-case hex SHA-256 of the PKIX DER; KeyID is its first 16 digits.
// RSA keys carry no creation time, so CreatedAt is the parse time.
func ParseRSA(data []byte) (ParsedKey, error) {
	return parseRSAAt(data, time.Now())
}

func parseRSAAt(data []byte, now time.Time) (ParsedKey, error) {
	if len(data) > MaxRSAKeyBytes {
		return ParsedKey{}, fmt.Errorf("%w: key is larger than %d bytes", ErrInvalidKey, MaxRSAKeyBytes)
	}
	block, rest := pem.Decode(data)
	if block == nil {
		return ParsedKey{}, fmt.Errorf("%w: expected a PEM encoded RSA public key", ErrInvalidKey)
	}
	if len(strings.TrimSpace(string(rest))) != 0 {
		return ParsedKey{}, fmt.Errorf("%w: expected exactly one PEM block", ErrInvalidKey)
	}
	var pub *rsa.PublicKey
	switch block.Type {
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		k, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return ParsedKey{}, fmt.Errorf("%w: only RSA keys are accepted", ErrInvalidKey)
		}
		pub = k
	case "RSA PUBLIC KEY":
		k, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
		}
		pub = k
	case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
		return ParsedKey{}, ErrPrivateKey
	default:
		return ParsedKey{}, fmt.Errorf("%w: expected a public key block, got %q", ErrInvalidKey, block.Type)
	}
	if bits := pub.N.BitLen(); bits < minRSABits {
		return ParsedKey{}, fmt.Errorf("%w: RSA key is %d bits, the minimum is %d", ErrWeakKey, bits, minRSABits)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	sum := sha256.Sum256(der)
	fp := strings.ToUpper(hex.EncodeToString(sum[:]))
	return ParsedKey{
		KeyType:     KeyTypeRSA,
		Fingerprint: fp,
		KeyID:       fp[:16],
		Algorithm:   "rsa",
		Bits:        pub.N.BitLen(),
		CreatedAt:   now.UTC(),
		PublicKey:   string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}, nil
}

// RSAKeys returns the registered RSA keys that are not revoked.
func RSAKeys(keys []Key) []Key {
	var out []Key
	for _, k := range keys {
		if k.KeyType == KeyTypeRSA && k.RevokedAt == nil {
			out = append(out, k)
		}
	}
	return out
}

// RSAKeysNamed narrows RSAKeys to those whose label equals name, the key
// name an apk signature file carries (".SIGN.RSA.<name>"). When none match
// it returns nil: callers decide whether to fall back to every key.
func RSAKeysNamed(keys []Key, name string) []Key {
	var out []Key
	for _, k := range RSAKeys(keys) {
		if k.Label == name {
			out = append(out, k)
		}
	}
	return out
}

// RSAPublicKeysPEM concatenates the PEM of every non-revoked RSA key, for
// serving to a client that takes its keys from a URL. It is empty when there
// are none.
func RSAPublicKeysPEM(keys []Key) string {
	var b strings.Builder
	for _, k := range RSAKeys(keys) {
		b.WriteString(strings.TrimSpace(k.PublicKey))
		b.WriteString("\n")
	}
	return b.String()
}

// VerifyRSA checks a PKCS#1 v1.5 signature over signed against every
// non-revoked RSA key and returns the first that verifies. hash is crypto.SHA256
// (apk ".SIGN.RSA256.") or crypto.SHA1 (apk ".SIGN.RSA."). SHA-1 is accepted
// only because apk-tools v2 signs with it; PGP signatures keep refusing it.
func VerifyRSA(keys []Key, signed, sig []byte, hash crypto.Hash) (Verified, error) {
	var digest []byte
	switch hash {
	case crypto.SHA256:
		sum := sha256.Sum256(signed)
		digest = sum[:]
	case crypto.SHA1:
		sum := sha1.Sum(signed) //nolint:gosec // see above // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
		digest = sum[:]
	default:
		return Verified{}, fmt.Errorf("%w: RSA signatures must use SHA-1 or SHA-256", ErrWeakHash)
	}
	cands := RSAKeys(keys)
	if len(cands) == 0 {
		return Verified{}, ErrUnknownSign
	}
	for _, k := range cands {
		block, _ := pem.Decode([]byte(k.PublicKey))
		if block == nil {
			continue
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			continue
		}
		pub, ok := parsed.(*rsa.PublicKey)
		if !ok {
			continue
		}
		if rsa.VerifyPKCS1v15(pub, hash, digest, sig) == nil {
			return Verified{Key: k, SignerFingerprint: k.Fingerprint, Hash: hash.String()}, nil
		}
	}
	return Verified{}, ErrBadSig
}
