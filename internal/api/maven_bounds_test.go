package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/maven"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func mavenBoundsRouter(body *countingBody, limit int64) http.Handler {
	reg := registry.NewManager()
	reg.Register(&maven.Adapter{
		Upstream:         "http://upstream.invalid/maven2",
		Client:           fakeUpstreamClient(body, http.Header{"Content-Type": {"application/xml"}}),
		MaxMetadataBytes: limit,
	})
	deps := Deps{
		Registry:             reg,
		Gateway:              cache.New(reg, memstore.New()),
		Tokens:               &fakeOCITokenStore{validToken: "cg_test", principal: auth.Principal{TenantID: "t1"}},
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	return NewRouter(deps)
}

func doMavenMetadata(router http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/maven/org/example/lib/maven-metadata.xml", nil)
	req.SetBasicAuth("token", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestMavenMetadataGET_OversizeIs502 covers UP-MVN-07: an endless upstream
// metadata body is cut off near the cap and answered with 502.
func TestMavenMetadataGET_OversizeIs502(t *testing.T) {
	const limit = 4096
	body := &countingBody{head: "<metadata>", endless: true}
	rec := doMavenMetadata(mavenBoundsRouter(body, limit))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %.200s)", rec.Code, rec.Body.String())
	}
	if got := body.read.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes of an endless body, want a stop near the %d byte cap", got, limit)
	}
}

// TestMavenMetadataGET_AtLimitStillServed checks a body of exactly the cap is not refused.
func TestMavenMetadataGET_AtLimitStillServed(t *testing.T) {
	const limit = 4096
	head, tail := "<metadata>", "</metadata>"
	doc := head + strings.Repeat(" ", limit-len(head)-len(tail)) + tail
	rec := doMavenMetadata(mavenBoundsRouter(&countingBody{head: doc}, limit))
	if rec.Code != http.StatusOK || rec.Body.Len() != limit {
		t.Fatalf("status = %d, len = %d, want 200 and %d bytes", rec.Code, rec.Body.Len(), limit)
	}
}
