package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func rsaPublicPEM(t *testing.T, pub any) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestSigningKeys_RSA(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("apk", "acmeapk"))
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub := rsaPublicPEM(t, &k.PublicKey)

	rec := e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin",
		map[string]any{"key_type": "rsa", "label": "alpine-devel@example.org-4a6a0840", "public_key": pub})
	var out signingKeyList
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		t.Fatalf("add rsa key: %d %s", rec.Code, rec.Body.String())
	}
	got := out.Data[0]
	if got.KeyType != signingkeys.KeyTypeRSA || got.Algorithm != "rsa" || got.Bits != 2048 || len(got.Fingerprint) != 64 ||
		got.Label != "alpine-devel@example.org-4a6a0840" {
		t.Fatalf("key = %+v", got)
	}
	if rec := e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin", map[string]any{"key_type": "rsa", "public_key": pub}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", rec.Code)
	}

	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	for name, body := range map[string]map[string]any{
		"missing key":    {"key_type": "rsa"},
		"not pem":        {"key_type": "rsa", "public_key": "aGVsbG8="},
		"non-rsa":        {"key_type": "rsa", "public_key": rsaPublicPEM(t, &ec.PublicKey)},
		"too small":      {"key_type": "rsa", "public_key": rsaPublicPEM(t, &small.PublicKey)},
		"unknown type":   {"key_type": "dsa", "public_key": pub},
		"pgp as rsa":     {"key_type": "rsa", "public_key": armoredPublic(t, testEntity(t, edConfig))},
		"rsa as default": {"public_key": pub},
	} {
		if rec := e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin", body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestSigningKeys_KeyTypeFollowsEcosystem(t *testing.T) {
	e := newRegistryEnv(t)
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub := rsaPublicPEM(t, &k.PublicKey)
	pgp := armoredPublic(t, testEntity(t, edConfig))

	apk := e.mustCreate(t, hostedBody("apk", "alpine-own"))
	for name, body := range map[string]map[string]any{
		"openpgp on apk":        {"key_type": "openpgp", "public_key": pgp},
		"default type on apk":   {"public_key": pgp},
		"default type rsa body": {"public_key": pub},
		"openpgp type rsa body": {"key_type": "openpgp", "public_key": pub},
	} {
		if rec := e.do(http.MethodPost, skPath("t1", apk.ID), "tok-admin", body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}

	apt := e.mustCreate(t, hostedBody("apt", "debian-own"))
	rec := e.do(http.MethodPost, skPath("t1", apt.ID), "tok-admin", map[string]any{"key_type": "rsa", "public_key": pub})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rsa on apt: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, skPath("t1", apt.ID), "tok-admin", map[string]any{"public_key": pgp}); rec.Code != http.StatusCreated {
		t.Fatalf("openpgp on apt: %d %s", rec.Code, rec.Body.String())
	}
}
