package signingkeys

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // apk v2 signatures
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
	"time"
)

func rsaKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pkixPEM(t *testing.T, pub any) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func registeredRSA(t *testing.T, k *rsa.PrivateKey, name string) Key {
	t.Helper()
	pk, err := ParseRSA(pkixPEM(t, &k.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	return Key{KeyType: KeyTypeRSA, Label: name, PublicKey: pk.PublicKey, Fingerprint: pk.Fingerprint, KeyID: pk.KeyID}
}

func signRSA(t *testing.T, k *rsa.PrivateKey, h crypto.Hash, msg []byte) []byte {
	t.Helper()
	var d []byte
	if h == crypto.SHA1 {
		s := sha1.Sum(msg) //nolint:gosec // apk v2 signatures
		d = s[:]
	} else {
		s := sha256.Sum256(msg)
		d = s[:]
	}
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, h, d)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func TestParseRSA_PKIXAndPKCS1Agree(t *testing.T) {
	k := rsaKey(t, 2048)
	a, err := ParseRSA(pkixPEM(t, &k.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseRSA(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&k.PublicKey)}))
	if err != nil {
		t.Fatal(err)
	}
	if a.Fingerprint != b.Fingerprint || a.PublicKey != b.PublicKey {
		t.Fatalf("PKIX and PKCS#1 differ: %+v vs %+v", a, b)
	}
	if a.KeyType != KeyTypeRSA || a.Algorithm != "rsa" || a.Bits != 2048 || len(a.Fingerprint) != 64 ||
		a.KeyID != a.Fingerprint[:16] || a.Fingerprint != strings.ToUpper(a.Fingerprint) ||
		!strings.HasPrefix(a.PublicKey, "-----BEGIN PUBLIC KEY-----") || a.CreatedAt.IsZero() {
		t.Fatalf("unexpected parse: %+v", a)
	}
}

func TestParseRSA_Refusals(t *testing.T) {
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	k := rsaKey(t, 2048)
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})

	if _, err := ParseRSA(pkixPEM(t, &rsaKey(t, 1024).PublicKey)); !errors.Is(err, ErrWeakKey) {
		t.Fatalf("1024-bit: %v", err)
	}
	if _, err := ParseRSA(pkixPEM(t, &ec.PublicKey)); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("ecdsa: %v", err)
	}
	if _, err := ParseRSA(priv); !errors.Is(err, ErrPrivateKey) {
		t.Fatalf("private: %v", err)
	}
	if _, err := ParseRSA([]byte("not pem")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("garbage: %v", err)
	}
	two := append(pkixPEM(t, &k.PublicKey), pkixPEM(t, &k.PublicKey)...)
	if _, err := ParseRSA(two); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("two blocks: %v", err)
	}
}

func TestVerifyRSA(t *testing.T) {
	signer, other := rsaKey(t, 2048), rsaKey(t, 2048)
	reg := registeredRSA(t, signer, "alpine-devel@example.org-4a6a0840")
	otherReg := registeredRSA(t, other, "other")
	msg := []byte("APKINDEX contents")

	for _, h := range []crypto.Hash{crypto.SHA1, crypto.SHA256} {
		sig := signRSA(t, signer, h, msg)
		v, err := VerifyRSA([]Key{otherReg, reg}, msg, sig, h)
		if err != nil || v.Key.Fingerprint != reg.Fingerprint || v.SignerFingerprint != reg.Fingerprint || v.Hash != h.String() {
			t.Fatalf("%v: %+v, %v", h, v, err)
		}
		if _, err := VerifyRSA([]Key{reg}, append([]byte("x"), msg...), sig, h); !errors.Is(err, ErrBadSig) {
			t.Fatalf("%v tampered: %v", h, err)
		}
		if _, err := VerifyRSA([]Key{otherReg}, msg, sig, h); !errors.Is(err, ErrBadSig) {
			t.Fatalf("%v wrong key: %v", h, err)
		}
	}
	// A SHA-256 signature does not verify as SHA-1.
	if _, err := VerifyRSA([]Key{reg}, msg, signRSA(t, signer, crypto.SHA256, msg), crypto.SHA1); !errors.Is(err, ErrBadSig) {
		t.Fatalf("hash mismatch: %v", err)
	}
	if _, err := VerifyRSA([]Key{reg}, msg, signRSA(t, signer, crypto.SHA256, msg), crypto.MD5); !errors.Is(err, ErrWeakHash) {
		t.Fatalf("md5: %v", err)
	}
}

func TestVerifyRSA_RevokedAndNoKeys(t *testing.T) {
	signer := rsaKey(t, 2048)
	reg := registeredRSA(t, signer, "k")
	msg := []byte("m")
	sig := signRSA(t, signer, crypto.SHA256, msg)

	now := time.Now()
	reg.RevokedAt = &now
	if _, err := VerifyRSA([]Key{reg}, msg, sig, crypto.SHA256); !errors.Is(err, ErrUnknownSign) {
		t.Fatalf("revoked: %v", err)
	}
	if _, err := VerifyRSA(nil, msg, sig, crypto.SHA256); !errors.Is(err, ErrUnknownSign) {
		t.Fatalf("none: %v", err)
	}
}

func TestRSAKeysNamedAndPEM(t *testing.T) {
	a, b := registeredRSA(t, rsaKey(t, 2048), "a"), registeredRSA(t, rsaKey(t, 2048), "b")
	pgpKey := Key{KeyType: KeyTypeOpenPGP, Label: "a", PublicKey: "-----BEGIN PGP PUBLIC KEY BLOCK-----"}
	keys := []Key{pgpKey, a, b}

	if got := RSAKeysNamed(keys, "a"); len(got) != 1 || got[0].Fingerprint != a.Fingerprint {
		t.Fatalf("named: %+v", got)
	}
	if got := RSAKeysNamed(keys, "zzz"); got != nil {
		t.Fatalf("unknown name: %+v", got)
	}
	pemOut := RSAPublicKeysPEM(keys)
	// "BEGIN PGP", not "PGP": random base64 key bytes can spell PGP.
	if strings.Count(pemOut, "BEGIN PUBLIC KEY") != 2 || strings.Contains(pemOut, "BEGIN PGP") {
		t.Fatalf("pem: %q", pemOut)
	}
	if RSAPublicKeysPEM([]Key{pgpKey}) != "" {
		t.Fatal("expected empty")
	}
}

func TestVerifyDetached_IgnoresRSAKeys(t *testing.T) {
	rk := registeredRSA(t, rsaKey(t, 2048), "k")
	if _, err := VerifyDetached([]Key{rk}, []byte("x"), []byte("sig")); !errors.Is(err, ErrUnknownSign) {
		t.Fatalf("got %v", err)
	}
}
