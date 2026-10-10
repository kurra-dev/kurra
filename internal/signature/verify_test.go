package signature

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
)

var testNow = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

type testKey struct {
	priv *ecdsa.PrivateKey
	key  registry.SigningKey
}

func newKey(t *testing.T, id string, expires time.Time) testKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return testKey{priv: priv, key: registry.SigningKey{ID: id, Algorithm: ecdsaP256, PublicKey: der, Expires: expires}}
}

func (k testKey) sign(t *testing.T, message string) registry.Signature {
	t.Helper()
	digest := sha256.Sum256([]byte(message))
	sig, err := ecdsa.SignASN1(rand.Reader, k.priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return registry.Signature{KeyID: k.key.ID, Sig: sig}
}

func signedBy(t *testing.T, k testKey, message string) registry.SignedVersion {
	return registry.SignedVersion{Message: []byte(message), Signatures: []registry.Signature{k.sign(t, message)}}
}

const msg = "pkg@1.0.0:sha512-AAAA"

func TestVerifySigned(t *testing.T) {
	good := newKey(t, "k1", time.Time{})
	other := newKey(t, "k2", time.Time{})

	t.Run("valid", func(t *testing.T) {
		r := verifySigned(signedBy(t, good, msg), []registry.SigningKey{good.key}, time.Time{}, testNow)
		if r.State != StateVerified || r.KeyID != "k1" {
			t.Fatalf("record = %+v", r)
		}
	})
	t.Run("tampered integrity", func(t *testing.T) {
		s := signedBy(t, good, msg)
		s.Message = []byte("pkg@1.0.0:sha512-BBBB")
		if r := verifySigned(s, []registry.SigningKey{good.key}, time.Time{}, testNow); r.State != StateInvalid {
			t.Fatalf("a signature over different bytes gave %q", r.State)
		}
	})
	t.Run("signed by a key the registry did not publish", func(t *testing.T) {
		if r := verifySigned(signedBy(t, other, msg), []registry.SigningKey{good.key}, time.Time{}, testNow); r.State != StateInvalid {
			t.Fatalf("a stranger's signature gave %q", r.State)
		}
	})
	t.Run("right key id, wrong key", func(t *testing.T) {
		impostor := newKey(t, "k1", time.Time{})
		if r := verifySigned(signedBy(t, impostor, msg), []registry.SigningKey{good.key}, time.Time{}, testNow); r.State != StateInvalid {
			t.Fatalf("a signature by another key under the published id gave %q", r.State)
		}
	})
	t.Run("unsigned", func(t *testing.T) {
		if r := verifySigned(registry.SignedVersion{Message: []byte(msg)}, []registry.SigningKey{good.key}, time.Time{}, testNow); r.State != StateUnsigned {
			t.Fatalf("no signature gave %q", r.State)
		}
	})
	t.Run("unsupported algorithm", func(t *testing.T) {
		k := good.key
		k.Algorithm = "rsa-sha256"
		if r := verifySigned(signedBy(t, good, msg), []registry.SigningKey{k}, time.Time{}, testNow); r.State != StateInvalid {
			t.Fatalf("a key of another algorithm gave %q", r.State)
		}
	})
	t.Run("one good signature among bad ones", func(t *testing.T) {
		s := signedBy(t, good, msg)
		s.Signatures = append([]registry.Signature{{KeyID: "k1", Sig: []byte("junk")}}, s.Signatures...)
		if r := verifySigned(s, []registry.SigningKey{good.key}, time.Time{}, testNow); r.State != StateVerified {
			t.Fatalf("record = %+v", r)
		}
	})
}

func TestVerifySigned_ExpiredKey(t *testing.T) {
	expires := testNow.Add(-24 * time.Hour)
	k := newKey(t, "old", expires)
	s := signedBy(t, k, msg)
	keys := []registry.SigningKey{k.key}

	if r := verifySigned(s, keys, expires.Add(-time.Hour), testNow); r.State != StateVerified {
		t.Fatalf("a version published before the key expired gave %q: %s", r.State, r.Reason)
	}
	if r := verifySigned(s, keys, expires.Add(time.Hour), testNow); r.State != StateInvalid {
		t.Fatalf("a version published after the key expired gave %q", r.State)
	}
	if r := verifySigned(s, keys, time.Time{}, testNow); r.State != StateInvalid {
		t.Fatalf("an expired key with no known publish time gave %q", r.State)
	}
	if r := verifySigned(s, keys, time.Time{}, expires.Add(-time.Hour)); r.State != StateVerified {
		t.Fatalf("a key that has not expired yet gave %q", r.State)
	}
}

// The registry's real signature for a real version, made with a key that has
// since expired, still verifies.
func TestVerifySigned_RealRegistryData(t *testing.T) {
	read := func(name string) []byte {
		b, err := os.ReadFile("../registry/npm/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tarball := registry.Artifact{Ecosystem: "npm", Name: "lodash", Path: "lodash/-/lodash-4.17.21.tgz"}
	signed, err := npm.New().SignedVersion(tarball, read("lodash-4.17.21-signed.json"))
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Keys []struct {
			KeyID   string  `json:"keyid"`
			KeyType string  `json:"keytype"`
			Key     []byte  `json:"key"`
			Expires *string `json:"expires"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(read("registry-keys.json"), &doc); err != nil {
		t.Fatal(err)
	}
	var keys []registry.SigningKey
	for _, k := range doc.Keys {
		key := registry.SigningKey{ID: k.KeyID, Algorithm: k.KeyType, PublicKey: k.Key}
		if k.Expires != nil {
			key.Expires, _ = time.Parse(time.RFC3339, *k.Expires)
		}
		keys = append(keys, key)
	}

	if r := verifySigned(signed, keys, signed.PublishedAt, testNow); r.State != StateVerified {
		t.Fatalf("the registry's own signature gave %q: %s", r.State, r.Reason)
	}
	if r := verifySigned(signed, keys, time.Time{}, testNow); r.State != StateInvalid {
		t.Fatalf("an expired key with no publish time gave %q", r.State)
	}
}
