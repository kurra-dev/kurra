package signingkeys

import (
	"crypto"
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

// MaxCosignKeyBytes bounds the PEM ParseCosign reads.
const MaxCosignKeyBytes = 16 << 10

// ParseCosign reads one cosign public key as a PEM "PUBLIC KEY" (PKIX), the
// form `cosign generate-key-pair` writes as cosign.pub, and returns it
// canonicalized. A key signs an image's payload with SHA-256: ECDSA on P-256,
// which cosign's signature specification requires, or RSA of at least 2048
// bits. It refuses private key material and any other key. The fingerprint is
// the upper-case hex SHA-256 of the PKIX DER; KeyID is its first 16 digits. A
// key carries no creation time, so CreatedAt is the parse time.
func ParseCosign(data []byte) (ParsedKey, error) {
	return parseCosignAt(data, time.Now())
}

func parseCosignAt(data []byte, now time.Time) (ParsedKey, error) {
	if len(data) > MaxCosignKeyBytes {
		return ParsedKey{}, fmt.Errorf("%w: key is larger than %d bytes", ErrInvalidKey, MaxCosignKeyBytes)
	}
	block, rest := pem.Decode(data)
	if block == nil {
		return ParsedKey{}, fmt.Errorf("%w: expected a PEM encoded public key", ErrInvalidKey)
	}
	if len(strings.TrimSpace(string(rest))) != 0 {
		return ParsedKey{}, fmt.Errorf("%w: expected exactly one PEM block", ErrInvalidKey)
	}
	switch block.Type {
	case "PUBLIC KEY":
	case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY", "ENCRYPTED SIGSTORE PRIVATE KEY":
		return ParsedKey{}, ErrPrivateKey
	default:
		return ParsedKey{}, fmt.Errorf("%w: expected a PUBLIC KEY block, got %q", ErrInvalidKey, block.Type)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	var algorithm string
	var bits int
	switch pub := parsed.(type) {
	case *ecdsa.PublicKey:
		if pub.Curve != elliptic.P256() {
			return ParsedKey{}, fmt.Errorf("%w: ECDSA keys must be on P-256", ErrWeakKey)
		}
		algorithm, bits = "ecdsa-p256", 256
	case *rsa.PublicKey:
		if pub.N.BitLen() < minRSABits {
			return ParsedKey{}, fmt.Errorf("%w: RSA key is %d bits, the minimum is %d", ErrWeakKey, pub.N.BitLen(), minRSABits)
		}
		algorithm, bits = "rsa", pub.N.BitLen()
	default:
		return ParsedKey{}, fmt.Errorf("%w: only ECDSA P-256 and RSA keys are accepted", ErrInvalidKey)
	}
	der, err := x509.MarshalPKIXPublicKey(parsed)
	if err != nil {
		return ParsedKey{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	sum := sha256.Sum256(der)
	fp := strings.ToUpper(hex.EncodeToString(sum[:]))
	return ParsedKey{
		KeyType:     KeyTypeCosign,
		Fingerprint: fp,
		KeyID:       fp[:16],
		Algorithm:   algorithm,
		Bits:        bits,
		CreatedAt:   now.UTC(),
		PublicKey:   string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}, nil
}

// CosignPublicKeys returns the public keys of the non-revoked cosign keys in
// keys, and the registered key each came from, for a verifier that takes keys
// and not records. A key whose PEM cannot be read is left out.
func CosignPublicKeys(keys []Key) (pubs []crypto.PublicKey, from []Key) {
	for _, k := range Active(keys, KeyTypeCosign) {
		block, _ := pem.Decode([]byte(k.PublicKey))
		if block == nil {
			continue
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			continue
		}
		pubs, from = append(pubs, pub), append(from, k)
	}
	return pubs, from
}

// VerifyCosign checks sig, the raw bytes of a cosign signature, over payload
// against every non-revoked cosign key and returns the first that verifies. An
// ECDSA signature is ASN.1 DER over the SHA-256 of payload, an RSA one PKCS#1
// v1.5 over the same hash. A signature does not name its key, so one that no
// key verifies is ErrUnknownSign when none is registered and ErrBadSig when
// some are: it was made by another key, or altered.
func VerifyCosign(keys []Key, payload, sig []byte) (Verified, error) {
	cands := Active(keys, KeyTypeCosign)
	if len(cands) == 0 {
		return Verified{}, ErrUnknownSign
	}
	digest := sha256.Sum256(payload)
	for _, k := range cands {
		block, _ := pem.Decode([]byte(k.PublicKey))
		if block == nil {
			continue
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			continue
		}
		switch pub := parsed.(type) {
		case *ecdsa.PublicKey:
			if ecdsa.VerifyASN1(pub, digest[:], sig) {
				return Verified{Key: k, SignerFingerprint: k.Fingerprint, Hash: crypto.SHA256.String()}, nil
			}
		case *rsa.PublicKey:
			if rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil {
				return Verified{Key: k, SignerFingerprint: k.Fingerprint, Hash: crypto.SHA256.String()}, nil
			}
		}
	}
	return Verified{}, ErrBadSig
}
