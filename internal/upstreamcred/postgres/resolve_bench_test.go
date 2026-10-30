package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/loadtest"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

// resolveBenchCredentials is how many credentials the workers resolve in
// turn: a tenant's handful of mirrors.
const resolveBenchCredentials = 8

// probeEvery is how often the pool probe runs its SELECT 1.
const probeEvery = 5 * time.Millisecond

// resolveReads counts the statements that load a credential's secret: only
// Resolve selects secret_ciphertext.
type resolveReads struct{ n *loadtest.Counter }

func (r resolveReads) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (r resolveReads) AfterQuery(_ context.Context, e *bun.QueryEvent) {
	if strings.HasPrefix(e.Query, "SELECT") && strings.Contains(e.Query, "secret_ciphertext") {
		r.n.Add(1)
	}
}

// BenchmarkResolve resolves a tenant's credentials from many clients at
// once, as the gateway does on every upstream call, while a probe runs a
// trivial query on the same pool every few milliseconds. probe-p99-ms is
// what any other request waits for a connection; db-reads/op is the share
// of resolutions that reached the database.
func BenchmarkResolve(b *testing.B) {
	e := setup(b)
	ctx := context.Background()
	tenantID := e.tenant(b)
	ids := make([]string, resolveBenchCredentials)
	for i := range ids {
		ids[i] = e.create(b, tenantID, fmt.Sprintf("bench-%d", i)).ID
	}
	reads := new(loadtest.Counter)
	e.db.AddQueryHook(resolveReads{reads})
	store := upstreamcredpg.New(e.db)

	for _, workers := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			for _, id := range ids {
				if _, err := store.Resolve(ctx, tenantID, id); err != nil {
					b.Fatalf("Resolve: %v", err)
				}
			}
			reads.Reset()
			stop := probePool(b, e.db)
			var mu sync.Mutex
			next := 0
			loadtest.Run(b, workers, func(ctx context.Context) error {
				mu.Lock()
				id := ids[next%len(ids)]
				next++
				mu.Unlock()
				_, err := store.Resolve(ctx, tenantID, id)
				return err
			})
			stop()
			reads.ReportPerOp(b, "db-reads/op")
		})
	}
}

// probePool runs SELECT 1 on database every probeEvery until stop, which
// reports its latencies as probe-p50-ms and probe-p99-ms.
func probePool(b *testing.B, database *bun.DB) (stop func()) {
	b.Helper()
	lat := new(loadtest.Latencies)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(probeEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			start := time.Now()
			var n int
			if err := database.NewRaw("SELECT 1").Scan(ctx, &n); err != nil {
				if ctx.Err() == nil {
					b.Errorf("probe: %v", err)
				}
				return
			}
			lat.Record(time.Since(start))
		}
	})
	return func() {
		cancel()
		wg.Wait()
		lat.Report(b, "probe")
	}
}
