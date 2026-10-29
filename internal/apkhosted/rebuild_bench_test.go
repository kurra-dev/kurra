package apkhosted_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/loadtest"
)

// countingStore counts index rebuilds: listing a repository's packages is the
// first step of building its index and nothing on the read path does it.
type countingStore struct {
	apkpackage.Store
	rebuilds *loadtest.Counter
}

func (s countingStore) ListListed(ctx context.Context, tenantID, registryID string, repo apkpackage.RepoRef) ([]apkpackage.Package, error) {
	s.rebuilds.Add(1)
	return s.Store.ListListed(ctx, tenantID, registryID, repo)
}

// benchRepoPackages is how many packages the benchmark repository lists
// besides the one each publish replaces, so a rebuild has real work to do.
const benchRepoPackages = 20

// BenchmarkHostedIndexAfterPublish runs a closed loop of APKINDEX.tar.gz
// requests against one repository while a new version of a package is
// published every `workers` requests, so each publish meets a burst of
// concurrent readers that all find the repository's snapshot stale.
// rebuilds/publish is how many times the index was built per publish, the
// publisher's own rebuild included.
func BenchmarkHostedIndexAfterPublish(b *testing.B) {
	// The request log would split the benchmark's output.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	e := newEnv(b)
	var rebuilds loadtest.Counter
	e.handler.Store = countingStore{Store: e.store, rebuilds: &rebuilds}
	for i := range benchRepoPackages {
		e.publish(b, e.hosted, pkg{name: fmt.Sprintf("bench-base%02d", i), version: "1.0-r0", arch: "x86_64"})
	}
	var (
		mu      sync.Mutex // publishes run one at a time, so versions only grow
		version int
	)
	publish := func() error {
		mu.Lock()
		defer mu.Unlock()
		version++
		p := pkg{name: "bench-moving", version: fmt.Sprintf("1.%d-r0", version), arch: "x86_64"}
		rec := e.upload(b, e.hosted, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch})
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
				if rec := e.get(e.hosted, branch+"/main/x86_64/APKINDEX.tar.gz", tokenMember); rec.Code != http.StatusOK {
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
