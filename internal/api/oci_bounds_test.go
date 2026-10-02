package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/upstream"
)

const ociBoundsDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func getOCIManifestByDigest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	deps, upstreams, _ := newOCITestDeps(t)
	stubOCIAdapterFactory(t, &fakeOCIAdapter{ecosystem: "docker", body: body})
	upstreams.byHostname["mirror.test"] = upstream.Upstream{TenantID: "t1", Ecosystem: "docker", UpstreamHost: "registry-1.docker.io"}

	req := httptest.NewRequest(http.MethodGet, "/v2/library/alpine/manifests/"+ociBoundsDigest, nil)
	req.Host = "mirror.test"
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	NewHostRouter(deps, http.NotFoundHandler()).ServeHTTP(rec, req)
	return rec
}

// TestOCIManifestGetHandler_OversizeManifestIs502 covers UP-OCI-17 on the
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

func relayOCIBody(body *countingBody, limit int64) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/v2/x", nil))
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body, ContentLength: -1}
	relayOCIResponse(c, resp, limit)
	c.Writer.WriteHeaderNow()
	return rec
}

// TestRelayOCIResponse_EndlessBodyStopsNearLimit covers the live-proxied
// tag manifest and tags/list paths: reading stops near the cap and the
// client gets 502.
func TestRelayOCIResponse_EndlessBodyStopsNearLimit(t *testing.T) {
	const limit = 4096
	body := &countingBody{head: `{"schemaVersion":2`, endless: true}
	rec := relayOCIBody(body, limit)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if got := body.read.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes of an endless body, want a stop near the %d byte cap", got, limit)
	}
}

func TestRelayOCIResponse_AtLimitStillRelayed(t *testing.T) {
	const limit = 4096
	rec := relayOCIBody(&countingBody{head: strings.Repeat("y", limit)}, limit)
	if rec.Code != http.StatusOK || rec.Body.Len() != limit {
		t.Fatalf("status = %d, len = %d, want 200 and %d bytes", rec.Code, rec.Body.Len(), limit)
	}
}

func TestOCIResponseLimit(t *testing.T) {
	cases := map[string]int64{
		"manifests/latest":                      ociMaxManifestBytes,
		"library/alpine/manifests/sha256:abcd":  ociMaxManifestBytes,
		"tags/list":                             ociMaxTagsBytes,
		"library/alpine/tags/list":              ociMaxTagsBytes,
		"library/alpine/referrers/sha256:abcde": ociMaxTagsBytes,
	}
	for path, want := range cases {
		if got := ociResponseLimit(path); got != want {
			t.Errorf("ociResponseLimit(%q) = %d, want %d", path, got, want)
		}
	}
}
