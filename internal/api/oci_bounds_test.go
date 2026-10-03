package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/upstream"
)

func getOCIManifestByDigest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	deps, upstreams, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: body})
	upstreams.byHostname["mirror.test"] = upstream.Upstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/"+ociDigestOf(body), nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	ociTestHostRouter(deps).ServeHTTP(rec, req)
	return rec
}

// TestOCIManifestGetHandler_OversizeManifestIs502 covers the size cap on the
// digest-addressed path: a manifest past the 4 MiB cap is refused, not relayed.
func TestOCIManifestGetHandler_OversizeManifestIs502(t *testing.T) {
	rec := getOCIManifestByDigest(t, strings.Repeat("x", ociMaxManifestBytes+1))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if rec.Body.Len() > 1024 {
		t.Fatalf("relayed %d body bytes of an oversize manifest", rec.Body.Len())
	}
}

func TestOCIManifestGetHandler_AtLimitManifestStillServed(t *testing.T) {
	rec := getOCIManifestByDigest(t, strings.Repeat("x", ociMaxManifestBytes))
	if rec.Code != http.StatusOK || rec.Body.Len() != ociMaxManifestBytes {
		t.Fatalf("status = %d, len = %d, want 200 and %d bytes", rec.Code, rec.Body.Len(), ociMaxManifestBytes)
	}
}

// An upstream answer past its cap on a live route is a 502 with nothing of the
// body; the cap itself is enforced where the answer is read (the adapter).
func TestOCIMirror_OversizeLiveAnswerIs502(t *testing.T) {
	deps, upstreams, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", metaErr: fmt.Errorf("oci: reading tags/list: %w", registry.ErrTooLarge)})
	upstreams.byHostname["mirror.test"] = upstream.Upstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}
	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/tags/list", nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	ociTestHostRouter(deps).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "UNAVAILABLE") {
		t.Fatalf("status = %d, body = %s, want 502 UNAVAILABLE", rec.Code, rec.Body)
	}
}
