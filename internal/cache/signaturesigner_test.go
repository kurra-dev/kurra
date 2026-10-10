package cache

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// testSigner stands in for an upstream registry's signing key.
type testSigner struct {
	priv *ecdsa.PrivateKey
	key  registry.SigningKey
}

func newTestSigner(t *testing.T, id string) *testSigner {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return &testSigner{priv: priv, key: registry.SigningKey{ID: id, Algorithm: "ecdsa-sha2-nistp256", PublicKey: der}}
}

func (s *testSigner) sign(t *testing.T, message string) registry.SignedVersion {
	t.Helper()
	digest := sha256.Sum256([]byte(message))
	sig, err := ecdsa.SignASN1(rand.Reader, s.priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return registry.SignedVersion{Message: []byte(message), Signatures: []registry.Signature{{KeyID: s.key.ID, Sig: sig}}}
}
