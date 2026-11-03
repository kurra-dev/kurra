package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// distroless/static is signed keyless on its index, which lists a manifest per
// platform; these are its real index and its amd64 manifest.
const (
	cosignIndexDigest = "sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3"
	cosignChildDigest = "sha256:2293b36c7c9082bf4115aab724b4d2cddec82c8eba39bf27ac0517e159acf150"
	cosignPayloadDgst = "sha256:68f6668f24ceb0ba70d7cbcbe152b97ccb68a28258230aa4779557de7d9c60a3"
)

func cosignFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "registry", "oci", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// cosignUpstream is the distroless/static repository.
type cosignUpstream struct {
	srv *httptest.Server
	mu  sync.Mutex
	// sigRequests counts requests for the signature tag, which an inheriting
	// manifest must not make.
	sigRequests int
	// requests is every request, as "<method> <path under the repository>".
	requests []string
}

// sent returns the requests sent so far and forgets them.
func (u *cosignUpstream) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.requests
	u.requests = nil
	return out
}

func newCosignUpstream(t *testing.T) *cosignUpstream {
	t.Helper()
	index := cosignFixture(t, "distroless-static.index.json")
	child := cosignFixture(t, "distroless-static.amd64.manifest.json")
	sigManifest := cosignFixture(t, "cosign-distroless-static.sig-manifest.json")
	payload := cosignFixture(t, "cosign-distroless-static.payload.json")
	sigTag := "sha256-" + strings.TrimPrefix(cosignIndexDigest, "sha256:") + ".sig"

	u := &cosignUpstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const base = "/v2/distroless/static/"
		u.mu.Lock()
		u.requests = append(u.requests, r.Method+" "+strings.TrimPrefix(r.URL.Path, base))
		u.mu.Unlock()
		serve := func(contentType, digest string, body []byte) {
			w.Header().Set("Content-Type", contentType)
			if digest != "" {
				w.Header().Set("Docker-Content-Digest", digest)
			}
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
		}
		switch strings.TrimPrefix(r.URL.Path, base) {
		case "manifests/latest", "manifests/" + cosignIndexDigest:
			serve("application/vnd.oci.image.index.v1+json", cosignIndexDigest, index)
		case "manifests/" + cosignChildDigest, "manifests/unsigned":
			serve("application/vnd.oci.image.manifest.v1+json", cosignChildDigest, child)
		case "manifests/" + sigTag:
			u.mu.Lock()
			u.sigRequests++
			u.mu.Unlock()
			serve("application/vnd.oci.image.manifest.v1+json", "", sigManifest)
		case "blobs/" + cosignPayloadDgst:
			serve("application/octet-stream", "", payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *cosignUpstream) sigCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sigRequests
}

type cosignMirrorEnv struct {
	deps    Deps
	reg     registries.Registry
	storage *memstore.Store
	up      *cosignUpstream
}

func newCosignMirrorEnv(t *testing.T) *cosignMirrorEnv {
	t.Helper()
	env := &cosignMirrorEnv{storage: memstore.New(), up: newCosignUpstream(t)}
	gw := cache.New(storagetest.Shared{Store: env.storage})
	gw.Signatures = signature.New(nil)
	env.deps = Deps{
		Gateway: gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		OCILineage:           ociregistry.NewMemoryLineage(),
	}
	env.reg = registries.Registry{
		ID: "22222222-2222-4222-8222-222222222222", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror,
		Slug: "gcr", Hostname: "gcr.registry.test", UpstreamURL: env.up.srv.URL,
	}
	return env
}

func (e *cosignMirrorEnv) get(path string) *httptest.ResponseRecorder {
	req := ociGet(path, "kurra_test")
	req.Host = "gcr.registry.test"
	return serveOCIHost(e.deps, e.reg, req)
}

// record is the build attestation kept for the manifest at digest: the
// fixture's signature is keyless, which is judged as an attestation. The
// registry signature record is for key-based signatures, and the mirror holds
// no keys.
func (e *cosignMirrorEnv) record(t *testing.T, digest string) (signature.Record, bool) {
	t.Helper()
	page, err := e.storage.ListPrefix(context.Background(), registries.StoragePrefix(e.reg.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range page.Objects {
		if !strings.Contains(o.Key, strings.TrimPrefix(digest, "sha256:")) {
			continue
		}
		rec, ok, err := e.deps.Gateway.Signatures.StoredAttestation(context.Background(), "t1", o.Key)
		if err != nil {
			t.Fatal(err)
		}
		return rec, ok
	}
	t.Fatalf("no stored manifest for %s among %v", digest, page.Objects)
	return signature.Record{}, false
}

// A client pulls an image by tag: it gets the signed index, then each manifest
// it needs by digest. The manifest has no signature of its own, and kurra never
// asks the registry for one.
func TestOCIMirror_AManifestOfASignedIndexInheritsItsVerification(t *testing.T) {
	env := newCosignMirrorEnv(t)

	if rec := env.get("/v2/distroless/static/manifests/latest"); rec.Code != http.StatusOK {
		t.Fatalf("index by tag: status %d", rec.Code)
	}
	idx, ok := env.record(t, cosignIndexDigest)
	if !ok || idx.State != signature.StateVerified || idx.KeyID == "" {
		t.Fatalf("index record = %+v, %v", idx, ok)
	}
	asked := env.up.sigCount()
	if asked == 0 {
		t.Fatal("the index's signature was never looked for")
	}

	if rec := env.get("/v2/distroless/static/manifests/" + cosignChildDigest); rec.Code != http.StatusOK {
		t.Fatalf("child by digest: status %d", rec.Code)
	}
	child, ok := env.record(t, cosignChildDigest)
	if !ok || child.State != signature.StateVerified || child.KeyID != idx.KeyID {
		t.Fatalf("child record = %+v, %v; want verified by %q", child, ok, idx.KeyID)
	}
	if env.up.sigCount() != asked {
		t.Fatalf("the child cost %d more signature requests", env.up.sigCount()-asked)
	}
}

// Without the index seen first there is no lineage, and the manifest is judged
// on its own: it has no signature.
func TestOCIMirror_AManifestPulledAloneIsJudgedOnItsOwn(t *testing.T) {
	env := newCosignMirrorEnv(t)
	if rec := env.get("/v2/distroless/static/manifests/" + cosignChildDigest); rec.Code != http.StatusOK {
		t.Fatalf("child by digest: status %d", rec.Code)
	}
	child, ok := env.record(t, cosignChildDigest)
	if !ok || child.State != signature.StateUnsigned {
		t.Fatalf("child record = %+v, %v; want unsigned", child, ok)
	}
}
