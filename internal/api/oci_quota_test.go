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

// A tag pulled again once its copy is past its freshness costs the hub one
// HEAD and no GET while it names the same manifest; a client's own HEAD of it
// is answered from that HEAD and the size of the copy held.
func TestOCIMirror_ATagPulledAgainCostsOneHead(t *testing.T) {
	e := newHubEnv(t, hubSpec{headDigest: true}, nil, "a")
	path := "/v2/a/app/manifests/v1"
	first := e.do("a", http.MethodGet, path)
	if first.Code != http.StatusOK {
		t.Fatalf("first pull = %d %s", first.Code, first.Body)
	}
	again := e.do("a", http.MethodGet, path)
	if again.Code != http.StatusOK || again.Body.String() != first.Body.String() {
		t.Fatalf("pulled again = %d %q, want the same manifest", again.Code, again.Body)
	}
	if gets, heads := e.hub.gets.Load(), e.hub.heads.Load(); gets != 1 || heads != 1 {
		t.Fatalf("hub sent %d GETs and %d HEADs, want 1 and 1", gets, heads)
	}

	head := e.do("a", http.MethodHead, path)
	_, digest := hubManifest("a/app", "v1")
	if head.Code != http.StatusOK || head.Header().Get("Docker-Content-Digest") != digest ||
		head.Header().Get("Content-Length") != strconv.Itoa(first.Body.Len()) || head.Body.Len() != 0 {
		t.Fatalf("client HEAD = %d %v %q", head.Code, head.Header(), head.Body)
	}
	if gets, heads := e.hub.gets.Load(), e.hub.heads.Load(); gets != 1 || heads != 2 {
		t.Fatalf("after the client's HEAD the hub sent %d GETs and %d HEADs, want 1 and 2", gets, heads)
	}
}

// A hub whose HEAD names no digest has its tag fetched again.
func TestOCIMirror_ATagWhoseHeadNamesNoDigestIsFetched(t *testing.T) {
	e := newHubEnv(t, hubSpec{headDigest: false}, nil, "a")
	for range 2 {
		if rec := e.do("a", http.MethodGet, "/v2/a/app/manifests/v1"); rec.Code != http.StatusOK {
			t.Fatalf("pull = %d %s", rec.Code, rec.Body)
		}
	}
	if gets, heads := e.hub.gets.Load(), e.hub.heads.Load(); gets != 2 || heads != 1 {
		t.Fatalf("hub sent %d GETs and %d HEADs, want 2 and 1", gets, heads)
	}
}

// A 429 to the anonymous egress holds back every anonymous mirror of that hub,
// without asking it again, and not a mirror with its own credential.
func TestOCIMirror_AnAnonymous429HoldsBackOnlyAnonymousCallers(t *testing.T) {
	e := newHubEnv(t, hubSpec{headDigest: true, throttle: "anonymous"}, nil, "a", "b", "paid")
	reg := e.regs["paid"]
	reg.UpstreamCredentialID = "cred-1"
	e.regs["paid"] = reg
	e.deps.Gateway.UpstreamCredentials = fixedCredentials{}

	if rec := e.do("a", http.MethodGet, "/v2/a/app/manifests/v1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("anonymous pull the hub throttled = %d, want 429", rec.Code)
	}
	sent := e.hub.throttled.Load() + e.hub.gets.Load() + e.hub.heads.Load()
	if rec := e.do("b", http.MethodGet, "/v2/b/app/manifests/v1"); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("another tenant's anonymous pull = %d, want 429 with Retry-After", rec.Code)
	}
	if now := e.hub.throttled.Load() + e.hub.gets.Load() + e.hub.heads.Load(); now != sent {
		t.Fatal("the hub was asked again while it held the anonymous egress back")
	}
	if rec := e.do("paid", http.MethodGet, "/v2/paid/app/manifests/v1"); rec.Code != http.StatusOK {
		t.Fatalf("a credentialed pull = %d %s, want it unaffected", rec.Code, rec.Body)
	}
}
