package signature

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const ecdsaP256 = "ecdsa-sha2-nistp256"

// verifySigned judges signed against keys. A key that has expired still
// verifies a version published before it did; with no known publish time, an
// expired key verifies nothing.
func verifySigned(signed registry.SignedVersion, keys []registry.SigningKey, publishedAt, now time.Time) Record {
	if len(signed.Signatures) == 0 {
		return Record{State: StateUnsigned, Reason: "the registry published no signature for this version"}
	}
	digest := sha256.Sum256(signed.Message)
	reason := "no signature for this version was made by a key the registry publishes"
	for _, sig := range signed.Signatures {
		for _, key := range keys {
			if key.ID != sig.KeyID || key.Algorithm != ecdsaP256 {
				continue
			}
			if !key.Expires.IsZero() && !now.Before(key.Expires) && (publishedAt.IsZero() || !publishedAt.Before(key.Expires)) {
				reason = "the signing key had expired by the time this version was published"
				continue
			}
			pub, ok := parseP256(key.PublicKey)
			if !ok {
				continue
			}
			if ecdsa.VerifyASN1(pub, digest[:], sig.Sig) {
				return Record{State: StateVerified, KeyID: key.ID}
			}
			reason = "the registry signature for this version does not verify"
		}
	}
	return Record{State: StateInvalid, Reason: reason}
}

func parseP256(der []byte) (*ecdsa.PublicKey, bool) {
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, false
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	return pub, ok && pub.Curve == elliptic.P256()
}
