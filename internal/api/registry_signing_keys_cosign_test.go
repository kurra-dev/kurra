package api

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func TestSigningKeys_CosignKeyOnAnImageMirror(t *testing.T) {
	e := newRegistryEnv(t)
	docker := e.mustCreate(t, map[string]any{"ecosystem": "docker", "kind": "mirror", "slug": "hub", "upstream_url": "https://93.184.216.34"})
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := rsaPublicPEM(t, &k.PublicKey)

	rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "cosign", "label": "release", "public_key": pub})
	var out signingKeyList
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		t.Fatalf("add cosign key: %d %s", rec.Code, rec.Body.String())
	}
	got := out.Data[0]
	if got.KeyType != signingkeys.KeyTypeCosign || got.Algorithm != "ecdsa-p256" || got.Bits != 256 || len(got.Fingerprint) != 64 || got.Label != "release" {
		t.Fatalf("key = %+v", got)
	}
	if strings.Contains(got.PublicKey, "PRIVATE") {
		t.Fatal("a private key was stored")
	}
	if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "cosign", "public_key": pub}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", rec.Code)
	}

	// RSA is the other form cosign signs with.
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "cosign", "public_key": rsaPublicPEM(t, &rk.PublicKey)}); rec.Code != http.StatusCreated {
		t.Fatalf("rsa cosign key: %d %s", rec.Code, rec.Body.String())
	}

	// A Docker mirror checks cosign signatures and nothing else.
	if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"public_key": armoredPublic(t, testEntity(t, edConfig))}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an openpgp key on a docker mirror: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "rsa", "public_key": rsaPublicPEM(t, &rk.PublicKey)}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an rsa (apk) key on a docker mirror: %d %s", rec.Code, rec.Body.String())
	}

	// A key that cannot be used is refused.
	ec384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	for name, key := range map[string]string{
		"missing":       "",
		"not pem":       "aGVsbG8=",
		"p-384":         rsaPublicPEM(t, &ec384.PublicKey),
		"rsa too small": rsaPublicPEM(t, &small.PublicKey),
		"ed25519":       rsaPublicPEM(t, edPub),
		"private key":   "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----",
	} {
		if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "cosign", "public_key": key}); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// A cosign key belongs where images or charts are signed with cosign: a Docker
// mirror, and a Helm mirror of an OCI registry. A classic chart repository, a
// hosted registry and every other ecosystem's mirror have no use for one.
func TestSigningKeys_CosignKeysApplyToImageMirrorsOnly(t *testing.T) {
	e := newRegistryEnv(t)
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub := rsaPublicPEM(t, &k.PublicKey)
	add := func(id string) int {
		return e.do(http.MethodPost, skPath("t1", id), "tok-admin", map[string]any{"key_type": "cosign", "public_key": pub}).Code
	}

	ociHelm := e.mustCreate(t, map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": "charts", "upstream_url": "https://93.184.216.34", "settings": map[string]any{"oci": true}})
	if code := add(ociHelm.ID); code != http.StatusCreated {
		t.Errorf("an OCI helm mirror: %d, want 201", code)
	}

	classicHelm := e.mustCreate(t, map[string]any{"ecosystem": "helm", "kind": "mirror", "slug": "classic", "upstream_url": publicUpstream})
	if code := add(classicHelm.ID); code != http.StatusUnprocessableEntity {
		t.Errorf("a classic helm mirror: %d, want 422", code)
	}
	for _, eco := range []string{"apt", "rpm", "maven"} {
		body := mirrorBody("m-" + eco)
		body["ecosystem"] = eco
		if code := add(e.mustCreate(t, body).ID); code != http.StatusUnprocessableEntity {
			t.Errorf("a %s mirror: %d, want 422", eco, code)
		}
	}
	if code := add(e.mustCreate(t, hostedBody("terraform", "acmetf")).ID); code != http.StatusUnprocessableEntity {
		t.Errorf("a hosted registry: %d, want 422", code)
	}
}
