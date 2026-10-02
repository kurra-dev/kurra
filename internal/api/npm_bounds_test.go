package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

func npmBoundsRouter(body *countingBody, limit int64) http.Handler {
	reg := registry.NewManager()
	reg.Register(&npm.Adapter{
		Upstream:         "http://upstream.invalid",
		Client:           fakeUpstreamClient(body, http.Header{"Content-Type": {"application/json"}}),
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
	return NewRouter(withNpmRegistries(deps))
}

// TestNpmMetadataGET_OversizePackumentIs502 covers that an upstream
// that never stops sending is cut off near the cap and answered with 502.
func TestNpmMetadataGET_OversizePackumentIs502(t *testing.T) {
	const limit = 4096
	body := &countingBody{head: `{"name":"left-pad","pad":"`, endless: true}
	rec := doNpmRequest(npmBoundsRouter(body, limit), http.MethodGet, "/npm/npmjs/left-pad", "cg_test", nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := body.read.Load(); got > limit+64<<10 {
		t.Fatalf("read %d bytes of an endless body, want a stop near the %d byte cap", got, limit)
	}
}

// TestNpmMetadataGET_AtLimitPackumentStillServed checks a body of exactly the cap is not refused.
func TestNpmMetadataGET_AtLimitPackumentStillServed(t *testing.T) {
	const limit = 4096
	prefix, suffix := `{"name":"left-pad","pad":"`, `"}`
	doc := prefix + strings.Repeat("a", limit-len(prefix)-len(suffix)) + suffix
	body := &countingBody{head: doc}
	rec := doNpmRequest(npmBoundsRouter(body, limit), http.MethodGet, "/npm/npmjs/left-pad", "cg_test", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %.200s)", rec.Code, rec.Body.String())
	}
}
