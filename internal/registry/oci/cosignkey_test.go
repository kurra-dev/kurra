package oci

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const imageRepo = "app/web"

var imageManifest = []byte(`{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + strings.Repeat("e", 64) + `"},"layers":[]}`)

// signer is a cosign key pair.
type signer struct {
	sign func(payload []byte) []byte
	pub  []byte // PKIX PEM
}

func ecdsaSigner(t *testing.T) signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{
		pub: pkixPEMOf(t, &k.PublicKey),
		sign: func(payload []byte) []byte {
			sum := sha256.Sum256(payload)
			sig, err := ecdsa.SignASN1(rand.Reader, k, sum[:])
			if err != nil {
				t.Fatal(err)
			}
			return sig
		},
	}
}

func rsaSigner(t *testing.T) signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return signer{
		pub: pkixPEMOf(t, &k.PublicKey),
		sign: func(payload []byte) []byte {
			sum := sha256.Sum256(payload)
			sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
			if err != nil {
				t.Fatal(err)
			}
			return sig
		},
	}
}

func pkixPEMOf(t *testing.T, pub any) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// cosignKeys is the key store of a mirror with these keys registered.
func cosignKeys(t *testing.T, signers ...signer) signingkeys.Provider {
	t.Helper()
	var keys []signingkeys.Key
	for _, s := range signers {
		pk, err := signingkeys.ParseCosign(s.pub)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, signingkeys.Key{KeyType: signingkeys.KeyTypeCosign, PublicKey: pk.PublicKey, Fingerprint: pk.Fingerprint, KeyID: pk.KeyID})
	}
	return func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
}

// simplePayload is the payload cosign signs: it names the image's digest.
func simplePayload(digest string) []byte {
	p, _ := json.Marshal(map[string]any{
		"critical": map[string]any{
			"identity": map[string]string{"docker-reference": "ghcr.io/" + imageRepo},
			"image":    map[string]string{"docker-manifest-digest": digest},
			"type":     "cosign container image signature",
		},
		"optional": nil,
	})
	return p
}

// layerOf is one signature of an image: its payload, and the annotations cosign
// writes. A keyless one carries a certificate.
type layerOf struct {
	payload []byte
	sig     []byte
	cert    string
	noSig   bool
}

// signatureRegistry serves one image's signature image.
type signatureRegistry struct {
	srv *httptest.Server

	mu       sync.Mutex
	tag      string
	manifest []byte
	blobs    map[string][]byte
	requests []string
	status   int
}

func newSignatureRegistry(t *testing.T, imageDigest string, layers ...layerOf) *signatureRegistry {
	t.Helper()
	r := &signatureRegistry{
		tag:   "sha256-" + strings.TrimPrefix(imageDigest, "sha256:") + ".sig",
		blobs: map[string][]byte{},
	}
	var ls []map[string]any
	for _, l := range layers {
		d := digestOf(l.payload)
		r.blobs[d] = l.payload
		annotations := map[string]string{}
		if !l.noSig {
			annotations[annoSignature] = base64.StdEncoding.EncodeToString(l.sig)
		}
		if l.cert != "" {
			annotations[annoCertificate] = l.cert
		}
		ls = append(ls, map[string]any{"mediaType": cosignPayloadType, "digest": d, "size": len(l.payload), "annotations": annotations})
	}
	if len(layers) > 0 {
		r.manifest, _ = json.Marshal(map[string]any{"schemaVersion": 2, "layers": ls})
	}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, req.Method+" "+req.URL.Path)
		if r.status != 0 {
			w.WriteHeader(r.status)
			return
		}
		switch {
		case req.URL.Path == "/v2/"+imageRepo+"/manifests/"+r.tag && r.manifest != nil:
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			if req.Method != http.MethodHead {
				_, _ = w.Write(r.manifest)
			}
		case strings.HasPrefix(req.URL.Path, "/v2/"+imageRepo+"/blobs/"):
			if b, ok := r.blobs[strings.TrimPrefix(req.URL.Path, "/v2/"+imageRepo+"/blobs/")]; ok {
				_, _ = w.Write(b)
				return
			}
			http.NotFound(w, req)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *signatureRegistry) adapter(ecosystem string, keys signingkeys.Provider) *Adapter {
	u, _ := url.Parse(r.srv.URL)
	a := New(ecosystem, u.Host)
	a.Scheme = "http"
	a.Client = r.srv.Client()
	a.Keys = keys
	return a
}

func (r *signatureRegistry) saw() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

func writeManifest(t *testing.T, body []byte) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

func imageArtOf(eco, digest string) registry.Artifact {
	return registry.Artifact{Ecosystem: eco, Name: imageRepo, Path: "manifests/" + digest}
}

func TestVerifyContent_AnImageSignedWithARegisteredKey(t *testing.T) {
	for name, s := range map[string]signer{"ecdsa": ecdsaSigner(t), "rsa": rsaSigner(t)} {
		t.Run(name, func(t *testing.T) {
			digest := digestOf(imageManifest)
			payload := simplePayload(digest)
			r := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: s.sign(payload)})
			v := r.adapter("docker", cosignKeys(t, s)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
			if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || len(v.KeyID) != 64 {
				t.Fatalf("verify = %+v", v)
			}
		})
	}
}

func TestVerifyContent_FindsWhatIsWrongWithAKeyBasedSignature(t *testing.T) {
	digest := digestOf(imageManifest)
	good, other := ecdsaSigner(t), ecdsaSigner(t)
	payload := simplePayload(digest)
	for _, tc := range []struct {
		name   string
		layers []layerOf
		state  registry.VerificationState
	}{
		{"signed by a key the mirror does not hold", []layerOf{{payload: payload, sig: other.sign(payload)}}, registry.VerificationUnverifiable},
		{"an altered signature", []layerOf{{payload: payload, sig: append(good.sign(payload), 0)}}, registry.VerificationUnverifiable},
		{"a payload that names another image", []layerOf{{payload: simplePayload(digestOf([]byte("another"))), sig: good.sign(simplePayload(digestOf([]byte("another"))))}}, registry.VerificationInvalid},
		{"a layer with no signature", []layerOf{{payload: payload, noSig: true}}, registry.VerificationInvalid},
		{"a payload that is not cosign's", []layerOf{{payload: []byte(`{"critical":{"type":"something else"}}`), sig: good.sign([]byte(`{"critical":{"type":"something else"}}`))}}, registry.VerificationInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSignatureRegistry(t, digest, tc.layers...)
			v := r.adapter("docker", cosignKeys(t, good)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
			if v.State != tc.state || v.Reason == "" {
				t.Fatalf("verify = %+v, want %s with a reason", v, tc.state)
			}
		})
	}
}

// A payload blob the registry serves with other bytes than its digest names.
func TestVerifyContent_APayloadThatIsNotItsDigestIsInvalid(t *testing.T) {
	digest := digestOf(imageManifest)
	s := ecdsaSigner(t)
	payload := simplePayload(digest)
	r := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: s.sign(payload)})
	r.mu.Lock()
	r.blobs[digestOf(payload)] = append(append([]byte{}, payload...), ' ')
	r.mu.Unlock()
	v := r.adapter("docker", cosignKeys(t, s)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v", v)
	}
}

// An image nobody signed costs no pull, and its registry signature and build
// attestation, judged one after the other, read what they look for once.
func TestVerifyContent_AnUnsignedImageCostsNoPullForEitherRecord(t *testing.T) {
	digest := digestOf(imageManifest)
	r := newSignatureRegistry(t, digest)
	a := r.adapter("docker", cosignKeys(t, ecdsaSigner(t)))
	art, file := imageArtOf("docker", digest), writeManifest(t, imageManifest)

	if v := a.VerifyContent(context.Background(), art, file); v.State != registry.VerificationUnsigned {
		t.Fatalf("registry signature = %+v", v)
	}
	if v := a.VerifyAttestation(context.Background(), art, file); v.State != registry.VerificationUnsigned {
		t.Fatalf("build attestation = %+v", v)
	}
	got := r.saw()
	if len(got) != 3 {
		t.Fatalf("requests = %v, want the three of one look", got)
	}
	for _, req := range got {
		if strings.HasPrefix(req, "GET ") && strings.Contains(req, "/manifests/") {
			t.Fatalf("a manifest was pulled for an unsigned image: %v", got)
		}
	}
}

// A keyless signature is the build attestation, not this record: an image with
// only that is unsigned here, and a keyless layer beside a key-based one does
// not stop the key-based one verifying.
func TestVerifyContent_AKeylessSignatureIsNotARegistrySignature(t *testing.T) {
	digest := digestOf(imageManifest)
	s := ecdsaSigner(t)
	payload := simplePayload(digest)

	keylessOnly := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: []byte("x"), cert: "-----BEGIN CERTIFICATE-----"})
	v := keylessOnly.adapter("docker", cosignKeys(t, s)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
	if v.State != registry.VerificationUnsigned || !strings.Contains(v.Reason, "keyless") {
		t.Fatalf("keyless only: %+v", v)
	}

	mixed := newSignatureRegistry(t, digest,
		layerOf{payload: payload, sig: []byte("x"), cert: "-----BEGIN CERTIFICATE-----"},
		layerOf{payload: payload, sig: s.sign(payload)},
	)
	if v := mixed.adapter("docker", cosignKeys(t, s)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest)); v.State != registry.VerificationVerified {
		t.Fatalf("keyless and keyed: %+v", v)
	}
}

func TestVerifyContent_NoCosignKeyToCheckAnImageAgainst(t *testing.T) {
	digest := digestOf(imageManifest)
	s := ecdsaSigner(t)
	payload := simplePayload(digest)
	r := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: s.sign(payload)})
	for name, keys := range map[string]signingkeys.Provider{"none registered": cosignKeys(t)} {
		if v := r.adapter("docker", keys).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest)); v.State != registry.VerificationUnverifiable {
			t.Fatalf("%s: %+v", name, v)
		}
	}
	// An openpgp key is no cosign key.
	openpgpOnly := func(context.Context) ([]signingkeys.Key, error) {
		return []signingkeys.Key{{KeyType: signingkeys.KeyTypeOpenPGP, Fingerprint: strings.Repeat("A", 40)}}, nil
	}
	if v := r.adapter("docker", openpgpOnly).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest)); v.State != registry.VerificationUnverifiable {
		t.Fatalf("openpgp only: %+v", v)
	}
	// Not bound to a registry: nothing to check against.
	if v := r.adapter("docker", nil).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest)); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound: %+v", v)
	}
	if got := r.saw(); len(got) != 0 {
		t.Fatalf("with nothing to check against the registry was asked %v", got)
	}
}

func TestVerifyContent_UpstreamErrorIsNotAVerdictOnAKeyBasedSignature(t *testing.T) {
	digest := digestOf(imageManifest)
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		r := newSignatureRegistry(t, digest)
		r.status = code
		v := r.adapter("docker", cosignKeys(t, ecdsaSigner(t))).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
		if v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: %+v", code, v)
		}
	}
}

// A signature image is not itself signed.
func TestVerifyContent_ASignatureImageIsNotSignedByAKey(t *testing.T) {
	digest := digestOf(imageManifest)
	r := newSignatureRegistry(t, digest)
	sigImage := []byte(`{"schemaVersion":2,"layers":[{"mediaType":"` + cosignPayloadType + `","digest":"sha256:` + strings.Repeat("a", 64) + `","size":1}]}`)
	v := r.adapter("docker", cosignKeys(t, ecdsaSigner(t))).VerifyContent(context.Background(), imageArtOf("docker", digestOf(sigImage)), writeManifest(t, sigImage))
	if v.State != registry.VerificationNotApplicable {
		t.Fatalf("verify = %+v", v)
	}
}

// A multi-platform image is signed once, at its index, and a platform's
// manifest is pulled by digest after it. The index vouches for what it lists,
// as a registry signature, and a keyless signature of the index is a separate
// thing that does not stand in for it.
func TestVerifyContent_AManifestInheritsAKeyBasedSignatureOfItsIndex(t *testing.T) {
	child := digestOf([]byte("a platform manifest"))
	index := []byte(`{"schemaVersion":2,"manifests":[{"digest":"` + child + `"}]}`)
	indexDigest := digestOf(index)
	s := ecdsaSigner(t)
	payload := simplePayload(indexDigest)
	r := newSignatureRegistry(t, indexDigest, layerOf{payload: payload, sig: s.sign(payload)})

	a := r.adapter("docker", cosignKeys(t, s))
	a.Lineage = NewMemoryLineage()
	ctx := context.Background()
	reg := func(art registry.Artifact) registry.Artifact { art.RegistryID = "reg-1"; return art }

	if v := a.VerifyContent(ctx, reg(imageArtOf("docker", indexDigest)), writeManifest(t, index)); v.State != registry.VerificationVerified {
		t.Fatalf("index = %+v", v)
	}
	before := len(r.saw())
	v := a.VerifyContent(ctx, reg(imageArtOf("docker", child)), writeManifest(t, []byte(`{"schemaVersion":2,"layers":[]}`)))
	if v.State != registry.VerificationVerified || v.KeyID == "" {
		t.Fatalf("child = %+v", v)
	}
	if len(r.saw()) != before {
		t.Fatal("the child's signature was looked up again")
	}
	// Inherited as the registry signature only: the child has no build attestation.
	if v := a.VerifyAttestation(ctx, reg(imageArtOf("docker", child)), writeManifest(t, []byte(`{"schemaVersion":2,"layers":[]}`))); v.State == registry.VerificationVerified {
		t.Fatalf("a key-based signature of the index vouched for the child's build attestation: %+v", v)
	}
}

// A chart has two forms of registry signature, and the best of them stands.
func TestVerifyContent_AChartIsVerifiedByEitherFormOfSignature(t *testing.T) {
	pgp := newSigner(t)
	cs := ecdsaSigner(t)
	both := func(context.Context) ([]signingkeys.Key, error) {
		pk, err := signingkeys.ParseCosign(cs.pub)
		if err != nil {
			t.Fatal(err)
		}
		pgpKeys, _ := registered(t, pgp)(context.Background())
		return append(pgpKeys, signingkeys.Key{KeyType: signingkeys.KeyTypeCosign, PublicKey: pk.PublicKey, Fingerprint: pk.Fingerprint, KeyID: pk.KeyID}), nil
	}

	// Signed by cosign key only: the chart layer is the image here, so the
	// signature names the chart manifest's digest.
	r := newChartRegistry(t)
	c := pushChart(t, r, chartArchive, nil)
	digest := strings.TrimPrefix(c.art.Path, "manifests/")
	payload := simplePayload(digest)
	sigReg := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: cs.sign(payload)})
	a := sigReg.adapter("helm", both)
	c.art.Name = imageRepo
	if v := a.VerifyContent(context.Background(), c.art, c.manifest); v.State != registry.VerificationVerified {
		t.Fatalf("cosign only: %+v", v)
	}

	// An unsigned chart is unsigned, whichever keys the mirror holds.
	unsigned := newSignatureRegistry(t, digest)
	for name, keys := range map[string]signingkeys.Provider{"both": both, "openpgp only": registered(t, pgp), "cosign only": cosignKeys(t, cs)} {
		v := unsigned.adapter("helm", keys).VerifyContent(context.Background(), c.art, c.manifest)
		if v.State != registry.VerificationUnsigned {
			t.Errorf("%s: %+v", name, v)
		}
	}

	// No key of either kind says so once, not per form.
	none := unsigned.adapter("helm", func(context.Context) ([]signingkeys.Key, error) { return nil, nil })
	if v := none.VerifyContent(context.Background(), c.art, c.manifest); v.State != registry.VerificationUnverifiable || v.Reason != reasonNoKeysAtAll {
		t.Errorf("no keys: %+v", v)
	}
}
