package npmhosted_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// countingNpmStore counts the reads a packument request makes.
type countingNpmStore struct {
	npmpackage.Store
	reads atomic.Int64
}

func (s *countingNpmStore) GetPackage(ctx context.Context, tenantID, registryID, name string) (npmpackage.Package, error) {
	s.reads.Add(1)
	return s.Store.GetPackage(ctx, tenantID, registryID, name)
}

func (s *countingNpmStore) ListVersions(ctx context.Context, tenantID, registryID, name string) ([]npmpackage.Version, error) {
	s.reads.Add(1)
	return s.Store.ListVersions(ctx, tenantID, registryID, name)
}

// benchBlocklist blocks one version and counts how often it is asked, each
// call standing for a governance store read.
type benchBlocklist struct {
	blocked string
	calls   atomic.Int64
}

func (b *benchBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.calls.Add(1)
	return b.verdict(art.Version), nil
}

func (b *benchBlocklist) CheckVersions(_ context.Context, _ auth.Principal, _ registry.Artifact, versions []string) (map[string]policy.Verdict, error) {
	b.calls.Add(1)
	var out map[string]policy.Verdict
	for _, v := range versions {
		if verdict := b.verdict(v); verdict.Decision != policy.Allow {
			out = map[string]policy.Verdict{v: verdict}
		}
	}
	return out, nil
}

func (b *benchBlocklist) verdict(v string) policy.Verdict {
	if v != "" && v == b.blocked {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged"}, Gates: []string{policy.GateGovernance}}
	}
	return policy.Verdict{Decision: policy.Allow}
}

// BenchmarkHostedPackument serves one package's packument with no blocklist,
// with a blocklist that blocks nothing, and with one blocked version, as a
// fresh GET and as a conditional GET of the current ETag. db-reads/op counts
// package store reads and blocklist/op governance lookups.
func BenchmarkHostedPackument(b *testing.B) {
	// The request log's write would otherwise be most of what is measured.
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.DiscardHandler))
	for _, n := range []int{50, 500} {
		env := newNpmEnvTB(b)
		router := api.NewRouter(env.deps)
		for i := range n {
			v := fmt.Sprintf("1.0.%d", i)
			if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", v, "t"+v)); rec.Code != http.StatusCreated {
				b.Fatalf("publish %s: %d %s", v, rec.Code, rec.Body)
			}
		}
		handler := env.deps.NpmHosted.(*npmhosted.Handler)
		store := &countingNpmStore{Store: handler.Store}
		handler.Store = store

		for _, mode := range []string{"no_blocklist", "none_blocked", "one_blocked"} {
			bl := &benchBlocklist{}
			switch mode {
			case "no_blocklist":
				env.deps.Gateway.Blocklist = nil
			case "one_blocked":
				bl.blocked = "1.0.3"
				fallthrough
			default:
				env.deps.Gateway.Blocklist = cache.NewCachedBlocklistChecker(bl)
			}
			for _, conditional := range []bool{false, true} {
				name := fmt.Sprintf("versions=%d/%s/fresh", n, mode)
				if conditional {
					name = fmt.Sprintf("versions=%d/%s/conditional", n, mode)
				}
				b.Run(name, func(b *testing.B) {
					etag := doNpmGet(router, "/npm/main/left-pad", "").Header.Get("ETag")
					if !conditional {
						etag = ""
					}
					want := http.StatusOK
					if conditional {
						want = http.StatusNotModified
					}
					store.reads.Store(0)
					bl.calls.Store(0)
					b.ReportAllocs()
					b.ResetTimer()
					for b.Loop() {
						req := httptest.NewRequest(http.MethodGet, "/npm/main/left-pad", nil)
						req.Header.Set("Authorization", "Bearer kurra_test")
						if etag != "" {
							req.Header.Set("If-None-Match", etag)
						}
						rec := httptest.NewRecorder()
						router.ServeHTTP(rec, req)
						if rec.Code != want {
							b.Fatalf("status = %d, want %d", rec.Code, want)
						}
					}
					b.ReportMetric(float64(store.reads.Load())/float64(b.N), "db-reads/op")
					b.ReportMetric(float64(bl.calls.Load())/float64(b.N), "blocklist/op")
				})
			}
		}
	}
}
