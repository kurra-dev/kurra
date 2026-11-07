package pypihosted_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/pypipackage"
	"github.com/kurra-dev/kurra/internal/registry"
)

// countingPyPIStore counts the reads a simple-index request makes.
type countingPyPIStore struct {
	pypipackage.Store
	reads atomic.Int64
}

func (s *countingPyPIStore) GetPackage(ctx context.Context, tenantID, registryID, name string) (pypipackage.Package, error) {
	s.reads.Add(1)
	return s.Store.GetPackage(ctx, tenantID, registryID, name)
}

func (s *countingPyPIStore) ListFiles(ctx context.Context, tenantID, registryID, name string) ([]pypipackage.File, error) {
	s.reads.Add(1)
	return s.Store.ListFiles(ctx, tenantID, registryID, name)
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

// BenchmarkHostedSimpleIndex serves one project's simple index with no
// blocklist, with a blocklist that blocks nothing, and with one blocked
// version, as a fresh GET and as a conditional GET of the current ETag.
// db-reads/op counts package store reads and blocklist/op governance lookups.
func BenchmarkHostedSimpleIndex(b *testing.B) {
	const path = "/pypi/main/simple/my-package/"
	// The request log's write would otherwise be most of what is measured.
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.DiscardHandler))
	for _, n := range []int{50, 500} {
		e := newEnvTB(b)
		router := e.router()
		for i := range n {
			mustUpload(b, router, uploadSpec{version: fmt.Sprintf("1.0.%d", i), content: []byte(fmt.Sprintf("sdist-%d", i))})
		}
		store := &countingPyPIStore{Store: e.handler.Store}
		e.handler.Store = store

		for _, mode := range []string{"no_blocklist", "none_blocked", "one_blocked"} {
			bl := &benchBlocklist{}
			switch mode {
			case "no_blocklist":
				e.handler.Gateway.Blocklist = nil
			case "one_blocked":
				bl.blocked = "1.0.3"
				fallthrough
			default:
				e.handler.Gateway.Blocklist = cache.NewCachedBlocklistChecker(bl)
			}
			for _, conditional := range []bool{false, true} {
				kind := "fresh"
				if conditional {
					kind = "conditional"
				}
				b.Run(fmt.Sprintf("versions=%d/%s/%s", n, mode, kind), func(b *testing.B) {
					etag := ""
					want := http.StatusOK
					if conditional {
						etag = get(router, path, "kurra_test").Header().Get("ETag")
						want = http.StatusNotModified
					}
					store.reads.Store(0)
					bl.calls.Store(0)
					b.ReportAllocs()
					b.ResetTimer()
					for b.Loop() {
						req := httptest.NewRequest(http.MethodGet, path, nil)
						req.SetBasicAuth("__token__", "kurra_test")
						req.Header.Set("Accept", "application/vnd.pypi.simple.v1+json")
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
