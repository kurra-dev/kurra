package rpmhosted_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// countingStore counts repodata rebuilds: listing a registry's packages is the
// first step of building its repodata and nothing else does it.
type countingStore struct {
	rpmpackage.Store
	rebuilds *loadtest.Counter
}

func (s countingStore) ListReady(ctx context.Context, tenantID, registryID string) ([]rpmpackage.Package, error) {
	s.rebuilds.Add(1)
	return s.Store.ListReady(ctx, tenantID, registryID)
}

// BenchmarkHostedRepodataAfterChange runs a closed loop of repomd.xml requests
// against one registry while one of its packages is removed or restored every
// `workers` requests, so each change meets a burst of concurrent readers that
// all find the registry's snapshot stale. rebuilds/change is how many times the
// repodata was built per change, the changing request's own rebuild included.
func BenchmarkHostedRepodataAfterChange(b *testing.B) {
	// The request log would split the benchmark's output.
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	e := newEnv(b)
	var rebuilds loadtest.Counter
	e.handler.Store = countingStore{Store: e.store, rebuilds: &rebuilds}
	e.mustUpload(b, e.hosted, readFile(b, testRPMFixture))
	e.mustUpload(b, e.hosted, headerFixture(b, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	var (
		mu      sync.Mutex // changes run one at a time, so they alternate
		toggles int
	)
	change := func() error {
		mu.Lock()
		defer mu.Unlock()
		toggles++
		action := "remove"
		if toggles%2 == 0 {
			action = "restore"
		}
		if rec := e.adminCall(e.hosted, action, tokenAdmin, sup); rec.Code != http.StatusOK {
			return fmt.Errorf("%s: status %d", action, rec.Code)
		}
		return nil
	}

	for _, workers := range []int{16, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			var ops, changes atomic.Int64
			rebuilds.Reset()
			loadtest.Run(b, workers, func(context.Context) error {
				if ops.Add(1)%int64(workers) == 1 {
					if err := change(); err != nil {
						return err
					}
					changes.Add(1)
				}
				if rec := e.getMember("/rpm/corp/repodata/repomd.xml"); rec.Code != http.StatusOK {
					return fmt.Errorf("repomd.xml: status %d", rec.Code)
				}
				return nil
			})
			rebuilds.ReportPerOp(b, "rebuilds/op")
			if n := changes.Load(); n > 0 {
				b.ReportMetric(float64(rebuilds.Load())/float64(n), "rebuilds/change")
			}
		})
	}
}
