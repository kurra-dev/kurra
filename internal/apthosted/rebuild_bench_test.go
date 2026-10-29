package apthosted_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/loadtest"
)

// countingStore counts index rebuilds: listing a suite's packages is the first
// step of building its indexes and nothing else on the read path does it.
type countingStore struct {
	aptpackage.Store
	rebuilds *loadtest.Counter
}

func (s countingStore) ListListed(ctx context.Context, tenantID, registryID, suite string) ([]aptpackage.Listed, error) {
	s.rebuilds.Add(1)
	return s.Store.ListListed(ctx, tenantID, registryID, suite)
}

// benchSuitePackages is how many packages the benchmark suite lists besides
// the one each publish replaces, so a rebuild has real work to do.
const benchSuitePackages = 20

// BenchmarkHostedIndexAfterPublish runs a closed loop of Packages.gz requests
// against one suite while a new version of a package is published every
// `workers` requests, so each publish meets a burst of concurrent readers that
// all find the suite's snapshot stale. rebuilds/publish is how many times the
// indexes were built per publish, the publisher's own rebuild included.
func BenchmarkHostedIndexAfterPublish(b *testing.B) {
	// The request log would split the benchmark's output.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	e := newEnv(b)
	var rebuilds loadtest.Counter
	e.handler.Store = countingStore{Store: e.store, rebuilds: &rebuilds}
	for i := range benchSuitePackages {
		e.publish(b, e.hosted, "stable", deb{name: fmt.Sprintf("bench-base%02d", i), version: "1.0", arch: "amd64"})
	}
	var (
		mu      sync.Mutex // publishes run one at a time, so versions only grow
		version int
	)
	publish := func() error {
		mu.Lock()
		defer mu.Unlock()
		version++
		d := deb{name: "bench-moving", version: fmt.Sprintf("1.%d", version), arch: "amd64"}
		rec := serve(e.router, uploadRequest(b, tokenMember, e.adminPath(e.hosted, "/apt-packages"), uploadForm{data: d.bytes(), suite: "stable"}))
		if rec.Code != http.StatusCreated {
			return fmt.Errorf("publish: status %d", rec.Code)
		}
		return nil
	}

	for _, workers := range []int{16, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			var ops, publishes atomic.Int64
			rebuilds.Reset()
			loadtest.Run(b, workers, func(context.Context) error {
				if ops.Add(1)%int64(workers) == 1 {
					if err := publish(); err != nil {
						return err
					}
					publishes.Add(1)
				}
				if rec := e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages.gz"); rec.Code != http.StatusOK {
					return fmt.Errorf("index: status %d", rec.Code)
				}
				return nil
			})
			rebuilds.ReportPerOp(b, "rebuilds/op")
			if n := publishes.Load(); n > 0 {
				b.ReportMetric(float64(rebuilds.Load())/float64(n), "rebuilds/publish")
			}
		})
	}
}
