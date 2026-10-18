package fixture

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func ociGet(t *testing.T, srv *httptest.Server, path string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// An image signed in cosign's bundle format has a referrer: a manifest whose
// subject is the image and whose layer is a bundle of a statement about its
// digest, found through the referrers API. An image without one has none.
func TestOCIBundleReferrers(t *testing.T) {
	srv := httptest.NewServer(OCI(OCIDefaultImages()))
	defer srv.Close()
	pub := func() *ecdsa.PublicKey {
		block, _ := pem.Decode([]byte(CosignPublicKey()))
		k, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return k.(*ecdsa.PublicKey)
	}()

	for _, tc := range []struct {
		repo    string
		keyless bool
		verify  bool
	}{
		{"conf-t1/bundlesigned", true, false},
		{"conf-t1/keybundle", false, true},
		{"conf-t1/wrongkeybundle", false, false},
	} {
		built, ok := OCIBuiltFor(tc.repo)
		if !ok {
			t.Fatalf("the default set has no %s", tc.repo)
		}
		code, body := ociGet(t, srv, "/v2/"+tc.repo+"/referrers/"+built.ManifestDigest)
		var idx struct {
			Manifests []struct {
				Digest       string `json:"digest"`
				ArtifactType string `json:"artifactType"`
			} `json:"manifests"`
		}
		if code != http.StatusOK || json.Unmarshal(body, &idx) != nil || len(idx.Manifests) != 1 ||
			idx.Manifests[0].ArtifactType != "application/vnd.dev.sigstore.bundle.v0.3+json" {
			t.Fatalf("%s referrers: %d %s", tc.repo, code, body)
		}
		code, manifest := ociGet(t, srv, "/v2/"+tc.repo+"/manifests/"+idx.Manifests[0].Digest)
		var m struct {
			Subject struct {
				Digest string `json:"digest"`
			} `json:"subject"`
			Layers []struct {
				Digest string `json:"digest"`
			} `json:"layers"`
		}
		if code != http.StatusOK || json.Unmarshal(manifest, &m) != nil || m.Subject.Digest != built.ManifestDigest || len(m.Layers) != 1 {
			t.Fatalf("%s referrer manifest: %d %s", tc.repo, code, manifest)
		}
		code, bundle := ociGet(t, srv, "/v2/"+tc.repo+"/blobs/"+m.Layers[0].Digest)
		var doc struct {
			VerificationMaterial map[string]json.RawMessage `json:"verificationMaterial"`
			DSSE                 struct {
				Payload    string `json:"payload"`
				Signatures []struct {
					Sig string `json:"sig"`
				} `json:"signatures"`
			} `json:"dsseEnvelope"`
		}
		if code != http.StatusOK || json.Unmarshal(bundle, &doc) != nil {
			t.Fatalf("%s bundle: %d %.80s", tc.repo, code, bundle)
		}
		if _, has := doc.VerificationMaterial["publicKey"]; has == tc.keyless {
			t.Errorf("%s: verification material is %v", tc.repo, doc.VerificationMaterial)
		}
		statement, _ := base64.StdEncoding.DecodeString(doc.DSSE.Payload)
		if !strings.Contains(string(statement), strings.TrimPrefix(built.ManifestDigest, "sha256:")) ||
			!strings.Contains(string(statement), "https://sigstore.dev/cosign/sign/v1") {
			t.Errorf("%s: the statement is %s", tc.repo, statement)
		}

		// A key-based bundle verifies with the suite's public key, or does not.
		if !tc.keyless {
			pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len("application/vnd.in-toto+json"), "application/vnd.in-toto+json", len(statement), statement)
			sum := sha256.Sum256([]byte(pae))
			sig, _ := base64.StdEncoding.DecodeString(doc.DSSE.Signatures[0].Sig)
			if got := ecdsa.VerifyASN1(pub, sum[:], sig); got != tc.verify {
				t.Errorf("%s: signature verifies with the suite's key = %v, want %v", tc.repo, got, tc.verify)
			}
		}
	}

	// An image with no bundle has no referrers, and a registry with the API says so
	// with an empty list.
	simple, _ := OCIBuiltFor("conf-t1/simple")
	code, body := ociGet(t, srv, "/v2/conf-t1/simple/referrers/"+simple.ManifestDigest)
	var empty struct {
		Manifests []any `json:"manifests"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &empty) != nil || len(empty.Manifests) != 0 {
		t.Errorf("an image with no bundle: %d %s", code, body)
	}
}
