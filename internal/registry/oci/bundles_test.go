package oci

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func hexOf(digest string) []byte {
	b, _ := hex.DecodeString(strings.TrimPrefix(digest, "sha256:"))
	return b
}

// keyedBundleOf is what `cosign sign --key ... --new-bundle-format` writes for
// an image: an in-toto statement about its digest in a DSSE envelope signed with
// the key, and the hint of the key where a certificate would be.
func keyedBundleOf(t *testing.T, key *ecdsa.PrivateKey, imageDigest, predicate string) []byte {
	t.Helper()
	statement := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + hex.EncodeToString(hexOf(imageDigest)) + `"}}],"predicateType":"` + predicate + `","predicate":{}}`)
	const payloadType = "application/vnd.in-toto+json"
	pae := fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(statement), statement)
	sum := sha256.Sum256([]byte(pae))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	hint := sha256.Sum256(der)
	out, _ := json.Marshal(map[string]any{
		"mediaType":            bundleArtifactType,
		"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": base64.StdEncoding.EncodeToString(hint[:])}},
		"dsseEnvelope": map[string]any{
			"payload":     base64.StdEncoding.EncodeToString(statement),
			"payloadType": payloadType,
			"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString(sig)}},
		},
	})
	return out
}

// keylessBundleOf is a keyless bundle that no Sigstore vouches for: the
// certificate and log entry of a real one, around a statement it did not sign.
func keylessBundleOf(t *testing.T, imageDigest string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../rubygems/testdata/rake-13.3.0.attestations.json")
	if err != nil {
		t.Fatal(err)
	}
	var real []map[string]any
	if json.Unmarshal(raw, &real) != nil || len(real) == 0 {
		var one map[string]any
		if err := json.Unmarshal(raw, &one); err != nil {
			t.Fatal(err)
		}
		real = []map[string]any{one}
	}
	statement := []byte(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":"` + hex.EncodeToString(hexOf(imageDigest)) + `"}}],"predicateType":"` + cosignSignPredicate + `","predicate":{}}`)
	delete(real[0], "messageSignature")
	real[0]["dsseEnvelope"] = map[string]any{
		"payload":     base64.StdEncoding.EncodeToString(statement),
		"payloadType": "application/vnd.in-toto+json",
		"signatures":  []map[string]string{{"sig": base64.StdEncoding.EncodeToString([]byte("not a signature"))}},
	}
	out, _ := json.Marshal(real[0])
	return out
}

// referrerRegistry serves what refers to images: through the referrers API, or
// only through the tag other clients keep the list under.
type referrerRegistry struct {
	srv *httptest.Server

	mu        sync.Mutex
	api       bool
	status    int // when set, a request for the referrers answers this
	referrers map[string][]referrerDescriptor
	manifests map[string][]byte
	blobs     map[string][]byte
	requests  []string
}

func newReferrerRegistry(t *testing.T, api bool) *referrerRegistry {
	t.Helper()
	r := &referrerRegistry{api: api, referrers: map[string][]referrerDescriptor{}, manifests: map[string][]byte{}, blobs: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, req.Method+" "+req.URL.Path)
		prefix := "/v2/" + imageRepo + "/"
		if !strings.HasPrefix(req.URL.Path, prefix) {
			http.NotFound(w, req)
			return
		}
		rest := strings.TrimPrefix(req.URL.Path, prefix)
		index := func(digest string) {
			w.Header().Set("Content-Type", acceptIndex)
			body, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": acceptIndex, "manifests": r.referrers[digest]})
			_, _ = w.Write(body)
		}
		switch {
		case strings.HasPrefix(rest, "referrers/"):
			if r.status != 0 {
				w.WriteHeader(r.status)
				return
			}
			if !r.api {
				http.NotFound(w, req)
				return
			}
			index(strings.TrimPrefix(rest, "referrers/"))
		case strings.HasPrefix(rest, "manifests/sha256-") && !strings.HasSuffix(rest, ".sig"):
			digest := "sha256:" + strings.TrimPrefix(rest, "manifests/sha256-")
			if r.api || len(r.referrers[digest]) == 0 {
				http.NotFound(w, req)
				return
			}
			index(digest)
		case strings.HasPrefix(rest, "manifests/sha256:"):
			if b, ok := r.manifests[strings.TrimPrefix(rest, "manifests/")]; ok {
				if req.Method != http.MethodHead {
					_, _ = w.Write(b)
				}
				return
			}
			http.NotFound(w, req)
		case strings.HasPrefix(rest, "blobs/"):
			if b, ok := r.blobs[strings.TrimPrefix(rest, "blobs/")]; ok {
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

// attach publishes bundle as a referrer of image, the way cosign does, and
// returns the referrer's manifest digest. subject is the digest the referrer
// names, which is the image's unless a test makes it another.
func (r *referrerRegistry) attach(image, subject string, bundle []byte, artifactType string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	blobDigest := digestOf(bundle)
	r.blobs[blobDigest] = bundle
	empty := []byte("{}")
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"artifactType":  artifactType,
		"config":        map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": digestOf(empty), "size": len(empty)},
		"layers":        []any{map[string]any{"mediaType": artifactType, "digest": blobDigest, "size": len(bundle)}},
		"subject":       map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": subject, "size": 100},
	})
	d := digestOf(manifest)
	r.manifests[d] = manifest
	r.referrers[image] = append(r.referrers[image], referrerDescriptor{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: d, ArtifactType: artifactType})
	return d
}

// attachListedAs is attach for a referrer listed under another type than its
// bundle layer's, as cosign's bundle format lists its signatures in the
// fallback tag's index.
func (r *referrerRegistry) attachListedAs(image string, bundle []byte, listed string) string {
	d := r.attach(image, image, bundle, bundleArtifactType)
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.referrers[image] {
		if r.referrers[image][i].Digest == d {
			r.referrers[image][i].ArtifactType = listed
		}
	}
	return d
}

func (r *referrerRegistry) adapter(keys signingkeys.Provider) *Adapter {
	u, _ := url.Parse(r.srv.URL)
	a := New("docker", u.Host)
	a.Scheme = "http"
	a.Client = r.srv.Client()
	a.Keys = keys
	return a
}

func (r *referrerRegistry) saw() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func keysOf(t *testing.T, keys ...*ecdsa.PrivateKey) signingkeys.Provider {
	t.Helper()
	var ss []signer
	for _, k := range keys {
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		ss = append(ss, signer{pub: []byte("-----BEGIN PUBLIC KEY-----\n" + base64.StdEncoding.EncodeToString(der) + "\n-----END PUBLIC KEY-----\n")})
	}
	return cosignKeys(t, ss...)
}

func judge(a *Adapter, digest string, t *testing.T) (registryVerdict, attestationVerdict registry.Verification) {
	t.Helper()
	art, file := imageArtOf("docker", digest), writeManifest(t, imageManifest)
	return a.VerifyContent(context.Background(), art, file), a.VerifyAttestation(context.Background(), art, file)
}

func TestVerifyContent_AKeyBasedBundleOfAnImage(t *testing.T) {
	for name, api := range map[string]bool{"through the referrers API": true, "through the fallback tag": false} {
		t.Run(name, func(t *testing.T) {
			digest, key := digestOf(imageManifest), newKey(t)
			r := newReferrerRegistry(t, api)
			r.attach(digest, digest, keyedBundleOf(t, key, digest, cosignSignPredicate), bundleArtifactType)

			sig, att := judge(r.adapter(keysOf(t, key)), digest, t)
			if sig.State != registry.VerificationVerified || sig.Scheme != registry.SchemeSignature || len(sig.KeyID) != 64 {
				t.Fatalf("registry signature = %+v", sig)
			}
			// A key-based bundle is no build attestation: it names no builder.
			if att.State == registry.VerificationVerified {
				t.Fatalf("build attestation = %+v", att)
			}
		})
	}
}

// cosign's bundle format lists a signature in the fallback tag's index under
// the empty config type, or none: it is still read, by its layer.
func TestVerifyContent_ABundleListedWithoutItsTypeIsRead(t *testing.T) {
	const emptyConfig = "application/vnd.oci.empty.v1+json"
	for _, listed := range []string{emptyConfig, ""} {
		t.Run("listed as "+listed, func(t *testing.T) {
			digest, key := digestOf(imageManifest), newKey(t)
			r := newReferrerRegistry(t, false)
			r.attachListedAs(digest, keyedBundleOf(t, key, digest, cosignSignPredicate), listed)
			if sig, _ := judge(r.adapter(keysOf(t, key)), digest, t); sig.State != registry.VerificationVerified {
				t.Fatalf("registry signature = %+v, want verified", sig)
			}
		})
	}
	// A referrer listed without a type that holds no bundle stays unread.
	digest, key := digestOf(imageManifest), newKey(t)
	r := newReferrerRegistry(t, false)
	r.attach(digest, digest, []byte(`{"spdxVersion":"SPDX-2.3"}`), "application/spdx+json")
	r.mu.Lock()
	r.referrers[digest][0].ArtifactType = emptyConfig
	r.mu.Unlock()
	if sig, _ := judge(r.adapter(keysOf(t, key)), digest, t); sig.State != registry.VerificationUnsigned {
		t.Fatalf("registry signature = %+v, want unsigned", sig)
	}
}

func TestVerifyContent_FindsWhatIsWrongWithAKeyBasedBundle(t *testing.T) {
	digest := digestOf(imageManifest)
	good, other := newKey(t), newKey(t)
	for _, tc := range []struct {
		name   string
		bundle func() []byte
		state  registry.VerificationState
	}{
		{"signed by a key the mirror does not hold", func() []byte { return keyedBundleOf(t, other, digest, cosignSignPredicate) }, registry.VerificationUnverifiable},
		{"about another image", func() []byte { return keyedBundleOf(t, good, digestOf([]byte("another")), cosignSignPredicate) }, registry.VerificationInvalid},
		{"an attestation of some other kind", func() []byte { return keyedBundleOf(t, good, digest, "https://slsa.dev/provenance/v1") }, registry.VerificationUnsigned},
		{"not a statement", func() []byte { return []byte(`{"mediaType":"` + bundleArtifactType + `","messageSignature":{}}`) }, registry.VerificationUnsigned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReferrerRegistry(t, true)
			r.attach(digest, digest, tc.bundle(), bundleArtifactType)
			sig, _ := judge(r.adapter(keysOf(t, good)), digest, t)
			if sig.State != tc.state || sig.Reason == "" {
				t.Fatalf("registry signature = %+v, want %s with a reason", sig, tc.state)
			}
		})
	}
}

// What is read from a referrer is held to what the registry said it was.
func TestVerifyContent_ReferrersThatAreNotBundlesOfThisImageAreIgnored(t *testing.T) {
	digest, key := digestOf(imageManifest), newKey(t)
	bundle := keyedBundleOf(t, key, digest, cosignSignPredicate)

	r := newReferrerRegistry(t, true)
	r.attach(digest, digest, bundle, "application/vnd.cyclonedx+json")              // another artifact type
	r.attach(digest, digestOf([]byte("another image")), bundle, bundleArtifactType) // names another subject
	tampered := r.attach(digest, digest, bundle, bundleArtifactType)                // the registry serves other bytes
	r.mu.Lock()
	r.manifests[tampered] = append(r.manifests[tampered], ' ')
	r.mu.Unlock()
	big := r.attach(digest, digest, bundle, bundleArtifactType)
	r.mu.Lock()
	r.manifests[big] = []byte(strings.Replace(string(r.manifests[big]), fmt.Sprintf(`"size":%d`, len(bundle)), fmt.Sprintf(`"size":%d`, maxBundleBytes+1), 1))
	r.manifests[digestOf(r.manifests[big])] = r.manifests[big]
	for i, d := range r.referrers[digest] {
		if d.Digest == big {
			r.referrers[digest][i].Digest = digestOf(r.manifests[big]) // an oversize bundle, under its own digest
		}
	}
	r.mu.Unlock()

	sig, _ := judge(r.adapter(keysOf(t, key)), digest, t)
	if sig.State != registry.VerificationUnsigned {
		t.Fatalf("registry signature = %+v, want unsigned", sig)
	}
}

// Only the first referrers of an image are looked at, so an image cannot make a
// mirror read without end.
func TestVerifyContent_OnlyTheFirstBundlesOfAnImageAreRead(t *testing.T) {
	digest, good, other := digestOf(imageManifest), newKey(t), newKey(t)
	r := newReferrerRegistry(t, true)
	for i := 0; i < maxBundleReferrers; i++ {
		r.attach(digest, digest, keyedBundleOf(t, other, digest, cosignSignPredicate), bundleArtifactType)
	}
	r.attach(digest, digest, keyedBundleOf(t, good, digest, cosignSignPredicate), bundleArtifactType) // one past the bound

	sig, _ := judge(r.adapter(keysOf(t, good)), digest, t)
	if sig.State == registry.VerificationVerified {
		t.Fatalf("a bundle past the bound was read: %+v", sig)
	}
	manifestPulls := 0
	for _, req := range r.saw() {
		if strings.HasPrefix(req, "GET ") && strings.Contains(req, "/manifests/sha256:") {
			manifestPulls++
		}
	}
	if manifestPulls != maxBundleReferrers {
		t.Fatalf("%d referrer manifests were pulled, want %d", manifestPulls, maxBundleReferrers)
	}
}

// A registry that fails when asked says nothing about the image.
func TestVerifyContent_AnErrorAskingForBundlesIsNotAVerdict(t *testing.T) {
	digest, key := digestOf(imageManifest), newKey(t)
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		r := newReferrerRegistry(t, true)
		r.status = code
		sig, att := judge(r.adapter(keysOf(t, key)), digest, t)
		if sig.State != registry.VerificationUnverifiable || att.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: %+v / %+v", code, sig, att)
		}
	}
}

// Bundles are looked for only when the signature image did not settle it.
func TestVerifyContent_ASignatureImageThatVerifiesIsNotFollowedByAReferrersRequest(t *testing.T) {
	digest := digestOf(imageManifest)
	s := ecdsaSigner(t)
	payload := simplePayload(digest)
	r := newSignatureRegistry(t, digest, layerOf{payload: payload, sig: s.sign(payload)})
	v := r.adapter("docker", cosignKeys(t, s)).VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
	if v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	for _, req := range r.saw() {
		if strings.Contains(req, "/referrers/") {
			t.Fatalf("referrers were asked for: %v", r.saw())
		}
	}
}

// The better of the two forms stands: a signature image by a key the mirror does
// not hold does not stop a bundle by one it does.
func TestVerifyContent_ABundleVerifiesWhereTheSignatureImageDoesNot(t *testing.T) {
	digest := digestOf(imageManifest)
	registered := newKey(t)

	// A registry that serves both forms: the signature image by another key, and
	// a bundle by the registered one.
	r := newReferrerRegistry(t, true)
	r.attach(digest, digest, keyedBundleOf(t, registered, digest, cosignSignPredicate), bundleArtifactType)
	stranger := ecdsaSigner(t)
	payload := simplePayload(digest)
	r.mu.Lock()
	r.blobs[digestOf(payload)] = payload
	sigManifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "layers": []any{map[string]any{
		"mediaType": cosignPayloadType, "digest": digestOf(payload), "size": len(payload),
		"annotations": map[string]string{annoSignature: base64.StdEncoding.EncodeToString(stranger.sign(payload))},
	}}})
	r.mu.Unlock()

	// The fake serves referrers; the signature image is answered at its tag by
	// wrapping the server.
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		tag := "/v2/" + imageRepo + "/manifests/sha256-" + strings.TrimPrefix(digest, "sha256:") + ".sig"
		if req.URL.Path == tag {
			if req.Method != http.MethodHead {
				_, _ = w.Write(sigManifest)
			}
			return
		}
		r.srv.Config.Handler.ServeHTTP(w, req)
	}))
	t.Cleanup(wrapped.Close)
	u, _ := url.Parse(wrapped.URL)
	a := New("docker", u.Host)
	a.Scheme, a.Client, a.Keys = "http", wrapped.Client(), keysOf(t, registered)

	v := a.VerifyContent(context.Background(), imageArtOf("docker", digest), writeManifest(t, imageManifest))
	if v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
}

// A bundle of a signed index vouches for the manifests it lists, as a registry
// signature.
func TestVerifyContent_AManifestInheritsAKeyBasedBundleOfItsIndex(t *testing.T) {
	child := digestOf([]byte("a platform manifest"))
	index := []byte(`{"schemaVersion":2,"manifests":[{"digest":"` + child + `"}]}`)
	indexDigest, key := digestOf(index), newKey(t)

	r := newReferrerRegistry(t, true)
	r.attach(indexDigest, indexDigest, keyedBundleOf(t, key, indexDigest, cosignSignPredicate), bundleArtifactType)
	a := r.adapter(keysOf(t, key))
	a.Lineage = NewMemoryLineage()
	ctx := context.Background()
	reg := func(art registry.Artifact) registry.Artifact { art.RegistryID = "reg-1"; return art }

	if v := a.VerifyContent(ctx, reg(imageArtOf("docker", indexDigest)), writeManifest(t, index)); v.State != registry.VerificationVerified {
		t.Fatalf("index = %+v", v)
	}
	before := len(r.saw())
	childFile := writeManifest(t, []byte(`{"schemaVersion":2,"layers":[]}`))
	if v := a.VerifyContent(ctx, reg(imageArtOf("docker", child)), childFile); v.State != registry.VerificationVerified {
		t.Fatalf("child = %+v", v)
	}
	if len(r.saw()) != before {
		t.Fatal("the child's signature was looked up again")
	}
}

// A keyless bundle is the build attestation. One no Sigstore vouches for is
// invalid, and one that is not about the image is too.
func TestVerifyAttestation_AKeylessBundleNoSigstoreVouchesForIsInvalid(t *testing.T) {
	digest := digestOf(imageManifest)
	r := newReferrerRegistry(t, true)
	r.attach(digest, digest, keylessBundleOf(t, digest), bundleArtifactType)
	r.attach(digest, digest, keylessBundleOf(t, digestOf([]byte("another"))), bundleArtifactType)

	_, att := judge(r.adapter(keysOf(t, newKey(t))), digest, t)
	if att.State != registry.VerificationInvalid || att.Scheme != registry.SchemeAttestation {
		t.Fatalf("build attestation = %+v", att)
	}

	// It is not a registry signature, whoever's key is registered.
	sig, _ := judge(r.adapter(keysOf(t, newKey(t))), digest, t)
	if sig.State != registry.VerificationUnsigned {
		t.Fatalf("registry signature = %+v, want unsigned", sig)
	}
}

// GitHub's attest-build-provenance publishes SLSA provenance about the image as
// a keyless bundle; verified, it is the image's build attestation, and its
// certificate names the build. The bundle is the real one published for an
// index of ghcr.io/actions/actions-runner, through the fallback tag as ghcr.io
// lists it.
func TestVerifyAttestation_AKeylessSLSAProvenanceBundle(t *testing.T) {
	const index = "sha256:759a1d94a15b05941aba5196974ff43fe15b4cbba29b694b35cbc32a1166b232"
	bundle, err := os.ReadFile("testdata/actions-runner.slsa-bundle.json")
	if err != nil {
		t.Fatal(err)
	}
	r := newReferrerRegistry(t, false)
	r.attach(index, index, bundle, bundleArtifactType)

	art, file := imageArtOf("docker", index), writeManifest(t, imageManifest)
	att := r.adapter(keysOf(t, newKey(t))).VerifyAttestation(context.Background(), art, file)
	if att.State != registry.VerificationVerified || att.Scheme != registry.SchemeAttestation || att.Provenance == nil {
		t.Fatalf("build attestation = %+v", att)
	}
	p := att.Provenance
	if p.Repository != "https://github.com/actions/runner" || p.PredicateType != slsaV1Predicate || p.Commit == "" || p.Workflow == "" {
		t.Fatalf("provenance = %+v", p)
	}

	// The bundle is about the index; a platform manifest it lists inherits the
	// verdict and the provenance, without its signature being looked up.
	child := digestOf([]byte("a platform manifest"))
	a := r.adapter(keysOf(t, newKey(t)))
	a.Lineage = NewMemoryLineage()
	reg := func(art registry.Artifact) registry.Artifact { art.RegistryID = "reg-1"; return art }
	indexFile := writeManifest(t, []byte(`{"schemaVersion":2,"manifests":[{"digest":"`+child+`"}]}`))
	if att := a.VerifyAttestation(context.Background(), reg(art), indexFile); att.State != registry.VerificationVerified {
		t.Fatalf("index = %+v", att)
	}
	before := len(r.saw())
	inherited := a.VerifyAttestation(context.Background(), reg(imageArtOf("docker", child)), writeManifest(t, imageManifest))
	ip := inherited.Provenance
	if inherited.State != registry.VerificationVerified || inherited.KeyID != att.KeyID || ip == nil || ip.Repository != p.Repository || ip.Commit != p.Commit || ip.RunURL != p.RunURL || ip.PredicateType != p.PredicateType || ip.LogURL != p.LogURL {
		t.Fatalf("platform manifest = %+v, provenance %+v", inherited, inherited.Provenance)
	}
	if len(r.saw()) != before {
		t.Fatal("the platform manifest's signature was looked up again")
	}

	// The same bundle says nothing about another image.
	other := digestOf([]byte("another image"))
	r = newReferrerRegistry(t, false)
	r.attach(other, other, bundle, bundleArtifactType)
	art = imageArtOf("docker", other)
	if att := r.adapter(keysOf(t, newKey(t))).VerifyAttestation(context.Background(), art, file); att.State == registry.VerificationVerified {
		t.Fatalf("a bundle about another image verified: %+v", att)
	}
}

func TestClassifyBundle(t *testing.T) {
	digest := digestOf(imageManifest)
	statement := func(predicate string) string {
		return base64.StdEncoding.EncodeToString([]byte(`{"predicateType":"` + predicate + `","subject":[{"digest":{"sha256":"` + hex.EncodeToString(hexOf(digest)) + `"}}]}`))
	}
	dsse := func(predicate string) map[string]any {
		return map[string]any{"payloadType": "application/vnd.in-toto+json", "payload": statement(predicate)}
	}
	for _, tc := range []struct {
		name    string
		doc     map[string]any
		ok      bool
		keyless bool
	}{
		{"keyless, one certificate", map[string]any{"verificationMaterial": map[string]any{"certificate": map[string]string{"rawBytes": "AA"}}, "dsseEnvelope": dsse(cosignSignPredicate)}, true, true},
		{"keyless, a chain", map[string]any{"verificationMaterial": map[string]any{"x509CertificateChain": map[string]any{}}, "dsseEnvelope": dsse(cosignSignPredicate)}, true, true},
		{"a key", map[string]any{"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": "AA"}}, "dsseEnvelope": dsse(cosignSignPredicate)}, true, false},
		{"keyless SLSA provenance v1", map[string]any{"verificationMaterial": map[string]any{"certificate": map[string]string{"rawBytes": "AA"}}, "dsseEnvelope": dsse(slsaV1Predicate)}, true, true},
		{"keyless SLSA provenance v0.2", map[string]any{"verificationMaterial": map[string]any{"certificate": map[string]string{"rawBytes": "AA"}}, "dsseEnvelope": dsse(slsaV02Predicate)}, true, true},
		{"SLSA provenance signed with a key", map[string]any{"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": "AA"}}, "dsseEnvelope": dsse(slsaV1Predicate)}, false, false},
		{"keyless, another predicate", map[string]any{"verificationMaterial": map[string]any{"certificate": map[string]string{"rawBytes": "AA"}}, "dsseEnvelope": dsse("https://spdx.dev/Document")}, false, false},
		{"no verification material", map[string]any{"verificationMaterial": map[string]any{}, "dsseEnvelope": dsse(cosignSignPredicate)}, false, false},
		{"a message signature", map[string]any{"verificationMaterial": map[string]any{"publicKey": map[string]string{"hint": "AA"}}, "messageSignature": map[string]any{}}, false, false},
	} {
		raw, _ := json.Marshal(tc.doc)
		got, ok := classifyBundle(raw)
		if ok != tc.ok || (ok && (got.keyless != tc.keyless || got.subject != digest)) {
			t.Errorf("%s: got %+v, %v; want ok=%v keyless=%v", tc.name, got, ok, tc.ok, tc.keyless)
		}
	}
	if _, ok := classifyBundle([]byte("not json")); ok {
		t.Error("garbage was classified")
	}
}
