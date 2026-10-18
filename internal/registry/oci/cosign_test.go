package oci

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// distroless/static is signed keyless by its publisher; the fixtures are its
// real signature image and payload.
const (
	signedDigest = "sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3"
	payloadDgst  = "sha256:68f6668f24ceb0ba70d7cbcbe152b97ccb68a28258230aa4779557de7d9c60a3"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sigRegistry serves one repository's signature image.
type sigRegistry struct {
	srv *httptest.Server

	mu       sync.Mutex
	sigTag   string
	manifest []byte
	payload  []byte
	status   int // when set, every request answers this
	requests []string
}

func newSigRegistry(t *testing.T) *sigRegistry {
	t.Helper()
	r := &sigRegistry{
		sigTag:   "sha256-" + strings.TrimPrefix(signedDigest, "sha256:") + ".sig",
		manifest: readFixture(t, "cosign-distroless-static.sig-manifest.json"),
		payload:  readFixture(t, "cosign-distroless-static.payload.json"),
	}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, req.Method+" "+req.URL.Path)
		if r.status != 0 {
			w.WriteHeader(r.status)
			return
		}
		switch req.URL.Path {
		case "/v2/distroless/static/manifests/" + r.sigTag:
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			if req.Method != http.MethodHead {
				_, _ = w.Write(r.manifest)
			}
		case "/v2/distroless/static/blobs/" + payloadDgst:
			_, _ = w.Write(r.payload)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *sigRegistry) adapter() *Adapter {
	u, _ := url.Parse(r.srv.URL)
	a := New("docker", u.Host)
	a.Scheme = "http"
	a.Client = r.srv.Client()
	return a
}

func (r *sigRegistry) saw() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

func imageArt(digest string) registry.Artifact {
	return registry.Artifact{Ecosystem: "docker", Name: "distroless/static", Path: "manifests/" + digest}
}

// manifestFile is the image manifest being judged. Its content only matters in
// that it is not itself a signature.
func manifestFile(t *testing.T) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, []byte(`{"schemaVersion":2,"manifests":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

func TestVerifyContent_RealKeylessSignature(t *testing.T) {
	r := newSigRegistry(t)
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeAttestation || v.KeyID == "" {
		t.Fatalf("verify = %+v", v)
	}
	t.Logf("signer: %s", v.KeyID)
}

// A signature that is genuine for one image, offered for another.
func TestVerifyContent_SignatureForADifferentImageIsInvalid(t *testing.T) {
	other := "sha256:" + strings.Repeat("ab", 32)
	r := newSigRegistry(t)
	r.sigTag = "sha256-" + strings.Repeat("ab", 32) + ".sig"
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(other), manifestFile(t))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_AlteredPayloadIsInvalid(t *testing.T) {
	r := newSigRegistry(t)
	r.payload = []byte(strings.Replace(string(r.payload), "gcr.io/distroless/static", "gcr.io/evil/static", 1))
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

// Same payload, signature replaced: the certificate does not vouch for it.
func TestVerifyContent_AlteredSignatureIsInvalid(t *testing.T) {
	r := newSigRegistry(t)
	var m map[string]any
	if err := json.Unmarshal(r.manifest, &m); err != nil {
		t.Fatal(err)
	}
	anno := m["layers"].([]any)[0].(map[string]any)["annotations"].(map[string]any)
	sig := anno["dev.cosignproject.cosign/signature"].(string)
	anno["dev.cosignproject.cosign/signature"] = "AAAA" + sig[4:]
	r.manifest, _ = json.Marshal(m)
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

// An image nobody signed costs no pull: a HEAD for its signature image, a
// request for its referrers and, where the registry has no referrers API, a HEAD
// for the tag they are kept under.
func TestVerifyContent_UnsignedImageCostsNoPull(t *testing.T) {
	r := newSigRegistry(t)
	r.sigTag = "something-else.sig"
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
	saw := r.saw()
	if len(saw) != 3 {
		t.Fatalf("requests = %v, want three", saw)
	}
	for _, req := range saw {
		if strings.HasPrefix(req, "GET ") && strings.Contains(req, "/manifests/") {
			t.Fatalf("a manifest was pulled for an unsigned image: %v", saw)
		}
	}
}

func TestVerifyContent_RegistryErrorIsNotAVerdict(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusForbidden} {
		r := newSigRegistry(t)
		r.status = code
		if v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t)); v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
}

// A payload layer with no certificate cannot say who signed.
func TestVerifyContent_SignatureWithoutCertificateIsNotChecked(t *testing.T) {
	r := newSigRegistry(t)
	var m map[string]any
	if err := json.Unmarshal(r.manifest, &m); err != nil {
		t.Fatal(err)
	}
	anno := m["layers"].([]any)[0].(map[string]any)["annotations"].(map[string]any)
	delete(anno, "dev.sigstore.cosign/certificate")
	delete(anno, "dev.sigstore.cosign/chain")
	r.manifest, _ = json.Marshal(m)
	// A key-based signature names no builder, so it is no build attestation. It
	// is not an unreadable one either: it is judged as the registry signature.
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationUnsigned || !strings.Contains(v.Reason, "key") {
		t.Fatalf("verify = %+v", v)
	}
}

// A signature manifest with no payload layer says nothing about a key.
func TestVerifyContent_SignatureWithoutPayloadLayerIsUnreadable(t *testing.T) {
	r := newSigRegistry(t)
	var m map[string]any
	if err := json.Unmarshal(r.manifest, &m); err != nil {
		t.Fatal(err)
	}
	m["layers"].([]any)[0].(map[string]any)["mediaType"] = "application/octet-stream"
	r.manifest, _ = json.Marshal(m)
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), manifestFile(t))
	if v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no cosign signature payload") || strings.Contains(v.Reason, "key") {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_ASignatureImageIsNotItselfSigned(t *testing.T) {
	r := newSigRegistry(t)
	sigManifest := filepath.Join("testdata", "cosign-distroless-static.sig-manifest.json")
	v := r.adapter().VerifyAttestation(context.Background(), imageArt(signedDigest), registry.ContentFile{Path: sigManifest})
	if v.State != registry.VerificationNotApplicable || len(r.saw()) != 0 {
		t.Fatalf("verify = %+v, requests = %v", v, r.saw())
	}
}

// indexFile is an image index listing the given manifests.
func indexFile(t *testing.T, children ...string) registry.ContentFile {
	t.Helper()
	var entries []map[string]any
	for _, c := range children {
		entries = append(entries, map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": c, "size": 100})
	}
	b, err := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json", "manifests": entries})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "index.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

// cosign signs the index, and a client then pulls each platform's manifest by
// digest. Those manifests carry no signature of their own, but the signed index
// names them.
func TestVerifyContent_AManifestInheritsFromTheSignedIndexThatListsIt(t *testing.T) {
	child := "sha256:" + strings.Repeat("c1", 32)
	other := "sha256:" + strings.Repeat("d2", 32)
	r := newSigRegistry(t)
	a := r.adapter()
	a.Lineage = NewMemoryLineage()
	ctx := context.Background()

	idxArt := imageArt(signedDigest)
	idxArt.RegistryID = "reg-1"
	v := a.VerifyAttestation(ctx, idxArt, indexFile(t, child))
	if v.State != registry.VerificationVerified {
		t.Fatalf("index = %+v", v)
	}
	signer := v.KeyID

	// The registry is not asked about the child at all: it is down, and the
	// child is still vouched for.
	r.mu.Lock()
	r.requests, r.status = nil, http.StatusInternalServerError
	r.mu.Unlock()
	childArt := imageArt(child)
	childArt.RegistryID = "reg-1"
	cv := a.VerifyAttestation(ctx, childArt, manifestFile(t))
	if cv.State != registry.VerificationVerified || cv.KeyID != signer || len(r.saw()) != 0 {
		t.Fatalf("child = %+v, requests = %v", cv, r.saw())
	}

	// A manifest the index does not list is not vouched for.
	r.mu.Lock()
	r.status = 0
	r.mu.Unlock()
	otherArt := imageArt(other)
	otherArt.RegistryID = "reg-1"
	if ov := a.VerifyAttestation(ctx, otherArt, manifestFile(t)); ov.State != registry.VerificationUnsigned {
		t.Fatalf("unlisted manifest = %+v, want unsigned", ov)
	}

	// Nor does another registry (another tenant's mirror) share it.
	childArt.RegistryID = "reg-2"
	if xv := a.VerifyAttestation(ctx, childArt, manifestFile(t)); xv.State != registry.VerificationUnsigned {
		t.Fatalf("same digest in another registry = %+v, want unsigned", xv)
	}
}

// An index that is not verified vouches for nothing it lists.
func TestVerifyContent_AnUnverifiedIndexVouchesForNothing(t *testing.T) {
	child := "sha256:" + strings.Repeat("c1", 32)
	r := newSigRegistry(t)
	r.sigTag = "something-else.sig" // no signature published
	a := r.adapter()
	a.Lineage = NewMemoryLineage()
	ctx := context.Background()

	idxArt := imageArt(signedDigest)
	idxArt.RegistryID = "reg-1"
	if v := a.VerifyAttestation(ctx, idxArt, indexFile(t, child)); v.State != registry.VerificationUnsigned {
		t.Fatalf("index = %+v", v)
	}
	childArt := imageArt(child)
	childArt.RegistryID = "reg-1"
	if v := a.VerifyAttestation(ctx, childArt, manifestFile(t)); v.State != registry.VerificationUnsigned {
		t.Fatalf("child = %+v, want unsigned", v)
	}
}

func TestVerifiesContent(t *testing.T) {
	a := New("docker", "example.test")
	for path, want := range map[string]bool{
		"manifests/" + signedDigest: true,
		"manifests/latest":          false,
		"manifests/sha256-abc.sig":  false,
		"blobs/" + signedDigest:     false,
		"tags/list":                 false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
}
