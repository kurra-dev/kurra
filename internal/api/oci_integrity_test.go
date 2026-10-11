package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func ociDigestOf(body string) string { return "sha256:" + sha256Hex(body) }

// getOCIDigestAddressed GETs kind ("blobs" or "manifests") at digest while the
// fake upstream answers upstreamBody; returns the response and the store.
func getOCIDigestAddressed(t *testing.T, kind, digest, upstreamBody string) (*httptest.ResponseRecorder, *memstore.Store) {
	t.Helper()
	deps, upstreams, _ := newOCITestDeps(t)
	store := memstore.New()
	deps.Gateway = cache.New(deps.Registry, storagetest.Shared{Store: store})
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: upstreamBody})
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/"+kind+"/"+digest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	ociTestHostRouter(deps, upstreams).ServeHTTP(rec, req)
	return rec, store
}

// A tag GET whose Docker-Content-Digest isn't the body's digest must not be
// filed under that digest.
func TestOCITagManifest_DigestMismatchNotStored(t *testing.T) {
	const body = `{"schemaVersion":2}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Docker-Content-Digest", ociDigestOf("some other manifest"))
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	deps, upstreams, _ := newOCITestDeps(t)
	store := memstore.New()
	deps.Gateway = cache.New(deps.Registry, storagetest.Shared{Store: store})
	upstreams.byHostname["mirror.test"] = ociTestUpstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: strings.TrimPrefix(srv.URL, "http://")}

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/latest", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer kurra_test")
	ociTestHostRouter(deps, upstreams).ServeHTTP(httptest.NewRecorder(), req)

	if n := store.Len(); n != 0 {
		t.Fatalf("%d objects stored under a digest the body does not hash to, want 0", n)
	}
}

// Bytes that don't hash to the requested digest are 502 and
// never stored; matching bytes are cached.
func TestOCIDigestAddressedGet_VerifiesDigest(t *testing.T) {
	for _, kind := range []string{"blobs", "manifests"} {
		t.Run(kind+"/tampered", func(t *testing.T) {
			rec, store := getOCIDigestAddressed(t, kind, ociDigestOf("genuine"), "tampered")
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", rec.Code)
			}
			if rec.Body.String() == "tampered" {
				t.Fatal("tampered bytes were relayed to the client")
			}
			if n := store.Len(); n != 0 {
				t.Fatalf("%d objects stored, want 0", n)
			}
		})
		t.Run(kind+"/genuine", func(t *testing.T) {
			rec, store := getOCIDigestAddressed(t, kind, ociDigestOf("genuine"), "genuine")
			if rec.Code != http.StatusOK || rec.Body.String() != "genuine" {
				t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
			}
			if n := store.Len(); n != 1 {
				t.Fatalf("%d objects stored, want 1", n)
			}
		})
	}
}
