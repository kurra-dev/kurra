package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	quotastore "github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// hubEnv is kurra in front of a fake Docker Hub, each tenant through its own
// anonymous mirror of it.
type hubEnv struct {
	hub     *fakeHub
	deps    Deps
	handler http.Handler
	regs    map[string]registries.Registry
}

func newHubEnv(t *testing.T, spec hubSpec, opts []cache.Option, tenants ...string) *hubEnv {
	t.Helper()
	SetAllowPrivateUpstreams(true)
	t.Cleanup(func() { SetAllowPrivateUpstreams(false) })
	e := &hubEnv{hub: newFakeHub(t, spec), regs: map[string]registries.Registry{}}
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, opts...)
	gw.Quota = quotastore.Adapter{Store: quotastore.NewMemStore()}
	tokens := &hubTokens{byToken: map[string]auth.Principal{}}
	e.deps = Deps{
		Gateway: gw, Tokens: tokens,
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
	}
	for i, tenant := range tenants {
		e.regs[tenant] = registries.Registry{
			ID: fmt.Sprintf("%08x-0000-4000-8000-000000000000", i+1), TenantID: tenant,
			Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, Slug: "hub-" + tenant,
			Hostname: "hub-" + tenant + ".registry.test", UpstreamURL: e.hub.srv.URL,
		}
		tokens.byToken["kurra_"+tenant] = auth.Principal{TenantID: tenant, UserID: tenant + "-dev", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
	}
	e.handler = NewOCIHostHandler(e.deps)
	return e
}

// do sends tenant's request for path through its mirror.
func (e *hubEnv) do(tenant, method, path string) *httptest.ResponseRecorder {
	reg := e.regs[tenant]
	req := httptest.NewRequestWithContext(registries.NewContext(context.Background(), reg), method, path, nil)
	req.Host = reg.Hostname
	req.Header.Set("Authorization", "Bearer kurra_"+tenant)
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

// Two tenants share a hub's anonymous limit of 4, so each has a share of 2:
// the one that has its two is refused while the other is owed one, with 429
// and a Retry-After of when its pulls leave the window, and the other's pull
// still goes.
func TestOCIMirror_AnonymousShareRefusal(t *testing.T) {
	e := newHubEnv(t, hubSpec{limit: 4, headDigest: true}, nil, "a", "b")
	for _, step := range []struct {
		tenant, tag string
		want        int
	}{{"a", "1", 200}, {"b", "1", 200}, {"a", "2", 200}, {"a", "3", 429}, {"b", "2", 200}} {
		rec := e.do(step.tenant, http.MethodGet, "/v2/"+step.tenant+"/app/manifests/"+step.tag)
		if rec.Code != step.want {
			t.Fatalf("%s pulling %s = %d %s, want %d", step.tenant, step.tag, rec.Code, rec.Body, step.want)
		}
		if rec.Code != http.StatusTooManyRequests {
			continue
		}
		if !strings.Contains(rec.Body.String(), "used its share") {
			t.Fatalf("refusal body %s, want it to say the tenant used its share", rec.Body)
		}
		secs, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
		if d := time.Duration(secs) * time.Second; d < 5*time.Hour || d > 6*time.Hour {
			t.Fatalf("Retry-After %s, want when its pulls leave the 6h window", d)
		}
	}
	if got := e.hub.gets.Load(); got != 4 {
		t.Fatalf("the hub was sent %d GETs, want 4", got)
	}
}
