package signingkeys

import (
	"crypto/ecdsa"
	stded25519 "crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

// certPEM is a self-signed certificate for pub, valid between the times given.
func certPEM(t *testing.T, name string, pub, priv any, notBefore, notAfter time.Time) []byte {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: notBefore, NotAfter: notAfter,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func ecCert(t *testing.T, name string, curve elliptic.Curve) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return certPEM(t, name, &k.PublicKey, k, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0))
}

func TestParseNotation_Certificates(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaCert := certPEM(t, "rsa", &rk.PublicKey, rk, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0))

	for name, tc := range map[string]struct {
		pem  []byte
		algo string
		bits int
	}{
		"p-256": {ecCert(t, "a", elliptic.P256()), "ecdsa-p256", 256},
		"p-384": {ecCert(t, "b", elliptic.P384()), "ecdsa-p384", 384},
		"p-521": {ecCert(t, "c", elliptic.P521()), "ecdsa-p521", 521},
		"rsa":   {rsaCert, "rsa", 2048},
	} {
		got, err := ParseNotation(tc.pem)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v, %d keys", name, err, len(got))
		}
		k := got[0]
		if k.KeyType != KeyTypeNotation || k.Algorithm != tc.algo || k.Bits != tc.bits || len(k.Fingerprint) != 64 || k.Fingerprint != strings.ToUpper(k.Fingerprint) || k.KeyID != k.Fingerprint[:16] || k.ExpiresAt == nil {
			t.Errorf("%s: %+v", name, k)
		}
		if !strings.HasPrefix(k.PublicKey, "-----BEGIN CERTIFICATE-----") {
			t.Errorf("%s: stored as %q", name, k.PublicKey[:30])
		}
	}
}

// A bundle of certificates is registered whole.
func TestParseNotation_ABundle(t *testing.T) {
	a, b := ecCert(t, "a", elliptic.P256()), ecCert(t, "b", elliptic.P256())
	got, err := ParseNotation(append(append([]byte{}, a...), b...))
	if err != nil || len(got) != 2 || got[0].Fingerprint == got[1].Fingerprint {
		t.Fatalf("%v, %+v", err, got)
	}
	if _, err := ParseNotation(append(append([]byte{}, a...), a...)); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("the same certificate twice: %v", err)
	}
	// All or none: one that cannot be used refuses the lot.
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	bad := certPEM(t, "weak", &weak.PublicKey, weak, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0))
	if _, err := ParseNotation(append(append([]byte{}, a...), bad...)); !errors.Is(err, ErrWeakKey) {
		t.Fatalf("a bundle with a weak key: %v", err)
	}
}

func TestParseNotation_Refusals(t *testing.T) {
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	edPub, edPriv, _ := stded25519.GenerateKey(rand.Reader)
	p224, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	ec := ecCert(t, "ec", elliptic.P256())
	var many []byte
	for i := 0; i <= MaxNotationCerts; i++ {
		many = append(many, ecCert(t, "n", elliptic.P256())...)
	}
	for name, tc := range map[string]struct {
		in   []byte
		want error
	}{
		"empty":                              {nil, ErrInvalidKey},
		"not pem":                            {[]byte("aGVsbG8="), ErrInvalidKey},
		"a public key":                       {pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("x")}), ErrInvalidKey},
		"a private key":                      {pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")}), ErrPrivateKey},
		"a private key beside a certificate": {append(append([]byte{}, ec...), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("x")})...), ErrPrivateKey},
		"garbage after a certificate":        {append(append([]byte{}, ec...), "junk"...), ErrInvalidKey},
		"not a certificate":                  {pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")}), ErrInvalidKey},
		"rsa too small":                      {certPEM(t, "w", &weak.PublicKey, weak, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0)), ErrWeakKey},
		"ed25519":                            {certPEM(t, "e", edPub, edPriv, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0)), ErrWeakKey},
		"p-224":                              {certPEM(t, "p", &p224.PublicKey, p224, time.Now().Add(-time.Hour), time.Now().AddDate(1, 0, 0)), ErrWeakKey},
		"too many":                           {many, ErrInvalidKey},
		"too large":                          {[]byte(strings.Repeat("A", MaxNotationCertBytes+1)), ErrInvalidKey},
	} {
		if _, err := ParseNotation(tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}

	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	expired := certPEM(t, "x", &k.PublicKey, k, time.Now().AddDate(-2, 0, 0), time.Now().Add(-time.Hour))
	if _, err := ParseNotation(expired); !errors.Is(err, ErrKeyExpired) {
		t.Errorf("expired: err = %v, want ErrKeyExpired", err)
	}
}

func TestNotationCertificates(t *testing.T) {
	good, err := ParseNotation(ecCert(t, "good", elliptic.P256()))
	if err != nil {
		t.Fatal(err)
	}
	revoked := time.Now()
	keys := []Key{
		{KeyType: KeyTypeNotation, PublicKey: good[0].PublicKey, Fingerprint: good[0].Fingerprint},
		{KeyType: KeyTypeNotation, PublicKey: good[0].PublicKey, Fingerprint: "REVOKED", RevokedAt: &revoked},
		{KeyType: KeyTypeNotation, PublicKey: "not a certificate", Fingerprint: "BROKEN"},
		{KeyType: KeyTypeCosign, PublicKey: good[0].PublicKey, Fingerprint: "COSIGN"},
	}
	certs, from := NotationCertificates(keys)
	if len(certs) != 1 || len(from) != 1 || from[0].Fingerprint != good[0].Fingerprint {
		t.Fatalf("certs = %d, from = %+v", len(certs), from)
	}
}
