package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func notationCertPEM(t *testing.T, notAfter time.Time) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "release"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestSigningKeys_NotationCertificateOnAnImageMirror(t *testing.T) {
	e := newRegistryEnv(t)
	docker := e.mustCreate(t, map[string]any{"ecosystem": "docker", "kind": "mirror", "slug": "hub", "upstream_url": "https://93.184.216.34"})
	cert := notationCertPEM(t, time.Now().AddDate(1, 0, 0))

	rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "notation", "label": "release CA", "public_key": cert})
	var out signingKeyList
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		t.Fatalf("add notation certificate: %d %s", rec.Code, rec.Body.String())
	}
	got := out.Data[0]
	if got.KeyType != signingkeys.KeyTypeNotation || got.Algorithm != "ecdsa-p256" || len(got.Fingerprint) != 64 || got.Label != "release CA" || got.ExpiresAtKey == nil {
		t.Fatalf("key = %+v", got)
	}
	if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "notation", "public_key": cert}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d", rec.Code)
	}

	// A certificate that cannot be used is refused.
	for name, in := range map[string]string{
		"missing":      "",
		"not pem":      "aGVsbG8=",
		"expired":      notationCertPEM(t, time.Now().Add(-time.Minute)),
		"private key":  "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----",
		"a cosign key": strings.Replace(cert, "CERTIFICATE", "PUBLIC KEY", 2),
	} {
		if rec := e.do(http.MethodPost, skPath("t1", docker.ID), "tok-admin", map[string]any{"key_type": "notation", "public_key": in}); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// A certificate belongs where images are signed with Notation: a Docker mirror,
// and a Helm mirror of an OCI registry.
func TestSigningKeys_NotationCertificatesApplyToImageMirrorsOnly(t *testing.T) {
	e := newRegistryEnv(t)
	add := func(id string) int {
		return e.do(http.MethodPost, skPath("t1", id), "tok-admin", map[string]any{"key_type": "notation", "public_key": notationCertPEM(t, time.Now().AddDate(1, 0, 0))}).Code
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
