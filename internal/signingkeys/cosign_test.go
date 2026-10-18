package signingkeys

import (
	"crypto"
	"crypto/ecdsa"
	stded25519 "crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
)

func cosignKeyOf(t *testing.T, pub []byte) Key {
	t.Helper()
	pk, err := ParseCosign(pub)
	if err != nil {
		t.Fatal(err)
	}
	return Key{KeyType: KeyTypeCosign, PublicKey: pk.PublicKey, Fingerprint: pk.Fingerprint, KeyID: pk.KeyID}
}

func TestParseCosign_AcceptsTheKeysCosignSignsWith(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	got, err := ParseCosign(pkixPEM(t, &ec.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyType != KeyTypeCosign || got.Algorithm != "ecdsa-p256" || got.Bits != 256 || len(got.Fingerprint) != 64 || got.KeyID != got.Fingerprint[:16] {
		t.Fatalf("ecdsa = %+v", got)
	}
	if strings.ToUpper(got.Fingerprint) != got.Fingerprint {
		t.Errorf("fingerprint %q is not upper-case hex", got.Fingerprint)
	}

	rk := rsaKey(t, 2048)
	got, err = ParseCosign(pkixPEM(t, &rk.PublicKey))
	if err != nil || got.Algorithm != "rsa" || got.Bits != 2048 {
		t.Fatalf("rsa = %+v, %v", got, err)
	}

	// The same key parses to the same fingerprint, so a duplicate is caught.
	again, _ := ParseCosign(pkixPEM(t, &rk.PublicKey))
	if again.Fingerprint != got.Fingerprint {
		t.Error("a key's fingerprint is not stable")
	}
	if !parseTime(got).Before(time.Now().Add(time.Minute)) {
		t.Error("created time is in the future")
	}
}

func parseTime(k ParsedKey) time.Time { return k.CreatedAt }

func TestParseCosign_RefusesWhatItCannotCheck(t *testing.T) {
	ec384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	edPub, _, _ := stded25519.GenerateKey(rand.Reader)
	good, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	goodPEM := string(pkixPEM(t, &good.PublicKey))

	for _, tc := range []struct {
		name string
		in   string
		want error
	}{
		{"not pem", "hello", ErrInvalidKey},
		{"p-384", string(pkixPEM(t, &ec384.PublicKey)), ErrWeakKey},
		{"rsa below 2048", string(pkixPEM(t, &rsaKey(t, 1024).PublicKey)), ErrWeakKey},
		{"ed25519", string(pkixPEM(t, edPub)), ErrInvalidKey},
		{"two keys", goodPEM + goodPEM, ErrInvalidKey},
		{"a private key", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----", ErrPrivateKey},
		{"a cosign private key", "-----BEGIN ENCRYPTED SIGSTORE PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED SIGSTORE PRIVATE KEY-----", ErrPrivateKey},
		{"a certificate", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----", ErrInvalidKey},
		{"too large", goodPEM + strings.Repeat("A", MaxCosignKeyBytes), ErrInvalidKey},
	} {
		if _, err := ParseCosign([]byte(tc.in)); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestVerifyCosign(t *testing.T) {
	payload := []byte(`{"critical":{"type":"cosign container image signature"}}`)
	sum := sha256.Sum256(payload)

	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecSig, _ := ecdsa.SignASN1(rand.Reader, ec, sum[:])
	otherSig, _ := ecdsa.SignASN1(rand.Reader, other, sum[:])
	rk := rsaKey(t, 2048)
	rsaSig, _ := rsa.SignPKCS1v15(rand.Reader, rk, crypto.SHA256, sum[:])

	ecKey, rsaK := cosignKeyOf(t, pkixPEM(t, &ec.PublicKey)), cosignKeyOf(t, pkixPEM(t, &rk.PublicKey))

	got, err := VerifyCosign([]Key{rsaK, ecKey}, payload, ecSig)
	if err != nil || got.SignerFingerprint != ecKey.Fingerprint {
		t.Fatalf("ecdsa: %+v, %v", got, err)
	}
	if got, err := VerifyCosign([]Key{ecKey, rsaK}, payload, rsaSig); err != nil || got.SignerFingerprint != rsaK.Fingerprint {
		t.Fatalf("rsa: %+v, %v", got, err)
	}

	// A signature by another key, or over other bytes, verifies against none.
	if _, err := VerifyCosign([]Key{ecKey, rsaK}, payload, otherSig); !errors.Is(err, ErrBadSig) {
		t.Errorf("another key's signature: %v", err)
	}
	if _, err := VerifyCosign([]Key{ecKey}, append(payload, ' '), ecSig); !errors.Is(err, ErrBadSig) {
		t.Errorf("another payload: %v", err)
	}

	// No key to check against, a revoked key, and keys of another type.
	if _, err := VerifyCosign(nil, payload, ecSig); !errors.Is(err, ErrUnknownSign) {
		t.Errorf("no keys: %v", err)
	}
	now := time.Now()
	revoked := ecKey
	revoked.RevokedAt = &now
	if _, err := VerifyCosign([]Key{revoked}, payload, ecSig); !errors.Is(err, ErrUnknownSign) {
		t.Errorf("revoked: %v", err)
	}
	notCosign := ecKey
	notCosign.KeyType = KeyTypeRSA
	if _, err := VerifyCosign([]Key{notCosign}, payload, ecSig); !errors.Is(err, ErrUnknownSign) {
		t.Errorf("another key type: %v", err)
	}
}
