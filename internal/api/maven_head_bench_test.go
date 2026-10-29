package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// mavenBenchUpstreamLatency is the round trip the fake upstream adds to every
// request, a public repository seen from a cloud region.
const mavenBenchUpstreamLatency = 20 * time.Millisecond

// mavenBenchJar is the size of every jar the fake upstream serves.
const mavenBenchJar = 64 << 10

// mavenBenchUpstream is a Maven repository that serves a jar for every
// org/acme/lib/<version>/lib-<version>.jar after mavenBenchUpstreamLatency,
// answers 404 for anything else, and counts requests and body bytes sent.
type mavenBenchUpstream struct {
	srv   *httptest.Server
	calls loadtest.Counter
	bytes loadtest.Counter
}

func newMavenBenchUpstream(b *testing.B) *mavenBenchUpstream {
	b.Helper()
	jar := bytes.Repeat([]byte("j"), mavenBenchJar)
	u := &mavenBenchUpstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.calls.Add(1)
		time.Sleep(mavenBenchUpstreamLatency)
		if !strings.HasSuffix(r.URL.Path, ".jar") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(jar)))
		if r.Method == http.MethodHead {
			return
		}
		n, _ := w.Write(jar)
		u.bytes.Add(int64(n))
	}))
	b.Cleanup(u.srv.Close)
	return u
}

func (u *mavenBenchUpstream) reset() {
	u.calls.Reset()
	u.bytes.Reset()
}

// newMavenHeadBench is a router with one Maven mirror of a
// mavenBenchUpstream, with no upstream or tenant rate limit in the way.
func newMavenHeadBench(b *testing.B) (http.Handler, *mavenBenchUpstream) {
	b.Helper()
	return newMavenBench(b, memstore.New(), nil)
}

// newMavenBench is newMavenHeadBench on store as the tenant's bucket, with
// tenantSettings as the tenant's settings.
func newMavenBench(b *testing.B, bucket storage.Store, tenantSettings map[string]any) (http.Handler, *mavenBenchUpstream) {
	b.Helper()
	gin.SetMode(gin.TestMode)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	up := newMavenBenchUpstream(b)
	store := newFakeRegistryStore()
	if _, err := store.Create(context.Background(), registries.Registry{
		TenantID: "t1", Ecosystem: ecosystem.Maven, Kind: registries.KindMirror,
		Slug: "central", DisplayName: "central", UpstreamURL: up.srv.URL,
	}); err != nil {
		b.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{MaxIdleConns: 256, MaxIdleConnsPerHost: 256}}
	b.Cleanup(client.CloseIdleConnections)
	gw := cache.New(storagetest.Shared{Store: bucket}, cache.WithUpstreamRateLimit(0, 0), cache.WithUpstreamMetadataRateLimit(0, 0))
	if tenantSettings != nil {
		gw.Settings = fakeSettingsResolver{settings: tenantSettings}
	}
	deps := Deps{
		Gateway: gw,
		Tokens: &fakeOCITokenStore{
			validToken: "kurra_test",
			principal:  auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
		},
		PermissionResolver:   NewPermissionResolver(rbactest.NewStore(), nil),
		Usage:                &fakeOCIUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RegistryResolver:     registries.NewResolver(store, registries.WithResolverTTL(time.Hour)),
		UpstreamHTTPClient:   client,
	}
	return NewRouter(deps), up
}

func mavenBenchJarPath(version int) string {
	v := strconv.Itoa(version)
	return "/maven/central/org/acme/lib/" + v + "/lib-" + v + ".jar"
}

func mavenBenchDo(h http.Handler, method, path string) int {
	req := httptest.NewRequest(method, path, nil)
	req.SetBasicAuth("ci", "kurra_test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// BenchmarkMavenMirrorHead sends HEAD requests for jars through a Maven
// mirror, as Maven and Gradle do to check that an artifact exists: jars
// already cached, and jars never fetched (each request a different one).
// upstream-calls/op and bytes-fetched/op are what each HEAD cost the
// upstream; errors/op is the share answered with anything but 200.
func BenchmarkMavenMirrorHead(b *testing.B) {
	const cachedJars = 64
	for _, cached := range []bool{true, false} {
		for _, workers := range []int{1, 16, 64} {
			name := "uncached"
			if cached {
				name = "cached"
			}
			b.Run(fmt.Sprintf("%s/workers=%d", name, workers), func(b *testing.B) {
				h, up := newMavenHeadBench(b)
				if cached {
					for v := range cachedJars {
						if code := mavenBenchDo(h, http.MethodGet, mavenBenchJarPath(v)); code != http.StatusOK {
							b.Fatalf("warming jar %d: status %d", v, code)
						}
					}
				}
				up.reset()
				var next atomic.Int64
				loadtest.Run(b, workers, func(context.Context) error {
					n := int(next.Add(1))
					v := n % cachedJars
					if !cached {
						v = cachedJars + n
					}
					if code := mavenBenchDo(h, http.MethodHead, mavenBenchJarPath(v)); code != http.StatusOK {
						return fmt.Errorf("status %d", code)
					}
					return nil
				})
				up.calls.ReportPerOp(b, "upstream-calls/op")
				up.bytes.ReportPerOp(b, "bytes-fetched/op")
			})
		}
	}
}
