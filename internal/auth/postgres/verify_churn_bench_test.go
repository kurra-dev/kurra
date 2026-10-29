package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// churnWorkers are the client counts the churn benchmark runs at.
var churnWorkers = []int{16, 64, 256}

// churnEvery is how many verifications pass between one CI job's token
// being revoked and the next job starting: a millisecond or two of cached
// verifications. Counting verifications rather than time keeps the cost per
// op the same however long a round runs.
const churnEvery = 1000

// fillCounter counts the token lookups that miss the cache: each one starts
// by selecting the token by its hash.
type fillCounter struct{ n *loadtest.Counter }

func (f fillCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context {
	return ctx
}

func (f fillCounter) AfterQuery(ctx context.Context, e *bun.QueryEvent) {
	if ctx.Value(uncountedKey{}) == nil && strings.Contains(e.Query, "(token_hash = ") {
		f.n.Add(1)
	}
}

// BenchmarkVerifyTokenRevocationChurn verifies many distinct tokens while a
// background job mints, uses and revokes one token after another, as a CI
// fleet minting a token per job does. db-queries/op and hit-ratio count the
// verifications only, not the churn's own statements.
func BenchmarkVerifyTokenRevocationChurn(b *testing.B) {
	env := newVerifyBenchEnv(b)
	fills := new(loadtest.Counter)
	env.database.AddQueryHook(fillCounter{fills})

	for _, workers := range churnWorkers {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			for _, tok := range env.distinct {
				if _, err := env.store.VerifyToken(context.Background(), tok); err != nil {
					b.Fatalf("VerifyToken: %v", err)
				}
			}
			env.store.WaitLastUsed()
			trigger := make(chan struct{}, 1)
			stop, revoked := runRevocationChurn(b, env, trigger)

			var next atomic.Int64
			env.queries.Reset()
			fills.Reset()
			start := time.Now()
			loadtest.Run(b, workers, func(ctx context.Context) error {
				i := next.Add(1)
				if i%churnEvery == 0 {
					select {
					case trigger <- struct{}{}:
					default: // the last job is still running
					}
				}
				_, err := env.store.VerifyToken(ctx, env.distinct[i%int64(len(env.distinct))])
				return err
			})
			elapsed := time.Since(start)
			stop()

			env.queries.ReportPerOp(b, "db-queries/op")
			b.ReportMetric(1-float64(fills.Load())/float64(b.N), "hit-ratio")
			b.ReportMetric(float64(revoked.Load())/elapsed.Seconds(), "revokes/s")
		})
	}
}

// runRevocationChurn mints a token, verifies it once and revokes it each
// time trigger fires, until stop is called, with uncounted statements.
func runRevocationChurn(b *testing.B, env verifyBenchEnv, trigger <-chan struct{}) (stop func(), revoked *atomic.Int64) {
	b.Helper()
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), uncountedKey{}, true))
	revoked = new(atomic.Int64)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-ctx.Done():
				return
			case <-trigger:
			}
			tok, err := env.store.CreateToken(ctx, env.tenantID, fmt.Sprintf("job-%d", i), tenancy.RolePublisher, env.userID)
			if err != nil {
				if ctx.Err() == nil {
					b.Errorf("CreateToken: %v", err)
				}
				return
			}
			if _, err := env.store.VerifyToken(ctx, tok.Plaintext); err != nil && ctx.Err() == nil {
				b.Errorf("VerifyToken: %v", err)
				return
			}
			if err := env.store.RevokeToken(ctx, env.tenantID, tok.ID); err != nil {
				if ctx.Err() == nil {
					b.Errorf("RevokeToken: %v", err)
				}
				return
			}
			revoked.Add(1)
		}
	})
	return func() {
		cancel()
		wg.Wait()
		env.store.WaitLastUsed()
	}, revoked
}
