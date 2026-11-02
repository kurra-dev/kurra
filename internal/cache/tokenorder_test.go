package cache

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// probedLimiter is a TokenBucket that calls onWait as each Wait begins.
type probedLimiter struct {
	*ratelimit.TokenBucket
	onWait func(key string)
}

func (p *probedLimiter) Wait(ctx context.Context, key string, rate, burst float64) error {
	if p.onWait != nil {
		p.onWait(key)
	}
	return p.TokenBucket.Wait(ctx, key, rate, burst)
}

// ledgerLimiter is a TokenBucket that counts, per key, the tokens it handed
// out and the tokens it holds once refunds are taken off.
type ledgerLimiter struct {
	*ratelimit.TokenBucket
	mu         sync.Mutex
	taken, net map[string]int
}

func newLedgerLimiter() *ledgerLimiter {
	return &ledgerLimiter{TokenBucket: ratelimit.NewTokenBucket(), taken: map[string]int{}, net: map[string]int{}}
}

func (l *ledgerLimiter) Wait(ctx context.Context, key string, rate, burst float64) error {
	err := l.TokenBucket.Wait(ctx, key, rate, burst)
	if err == nil {
		l.add(key, rate, 1)
	}
	return err
}

func (l *ledgerLimiter) Allow(key string, rate, burst float64) (bool, time.Duration, int) {
	ok, retry, left := l.TokenBucket.Allow(key, rate, burst)
	if ok {
		l.add(key, rate, 1)
	}
	return ok, retry, left
}

func (l *ledgerLimiter) Refund(key string, rate, burst float64) {
	l.TokenBucket.Refund(key, rate, burst)
	l.add(key, rate, -1)
}

func (l *ledgerLimiter) add(key string, rate float64, n int) {
	if rate <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > 0 {
		l.taken[key]++
	}
	l.net[key] += n
}

func (l *ledgerLimiter) snapshot() (taken, net map[string]int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	taken, net = make(map[string]int, len(l.taken)), make(map[string]int, len(l.net))
	for k, v := range l.taken {
		taken[k] = v
	}
	for k, v := range l.net {
		net[k] = v
	}
	return taken, net
}

const tokenOrderHost = "registry.example"

func tokenOrderAdapter() registry.Adapter {
	return &upstreamHostQuotaAdapter{
		quotaReportingFakeAdapter: quotaReportingFakeAdapter{fakeAdapter: fakeAdapter{name: "docker", body: "x"}},
		host:                      tokenOrderHost,
	}
}

// artifactSlotsHeld is how many artifact slots toward tokenOrderHost gw has
// handed out.
func artifactSlotsHeld(gw *Gateway) int64 {
	c := gw.inflightCaps
	if c.fair {
		return c.artifact.Stats().Executing
	}
	return int64(c.slots.InUse("host:" + registry.HostKey(tokenOrderHost)))
}

func slotHeldWaits(t *testing.T, reader *sdkmetric.ManualReader) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, dp := range sumDataPoints(t, &rm, "cache.upstream_fq.slot_held_waiting") {
		n += dp.Value
	}
	return n
}

func fairName(fair bool) string {
	if fair {
		return "fair queuing"
	}
	return "fair queuing off"
}

func noopCall(context.Context, *registry.Credential) (int, error) { return 0, nil }

// A call waiting for its credential's or its tenant's token holds no slot: a
// call of another tenant takes the host's only slot meanwhile, at once.
func TestCallUpstream_NoSlotHeldDuringACallerTokenWait(t *testing.T) {
	for _, fair := range []bool{true, false} {
		for _, tc := range []struct {
			name, prefix, credential string
			rate, burst              float64
		}{
			// Two tokens a second with a burst of one: the second call waits
			// half a second on the bucket named.
			{"credential", "credential:", "c1", 1000, 1000},
			{"tenant", "tenant:", "", 2, 1},
		} {
			t.Run(fairName(fair)+"/"+tc.name, func(t *testing.T) {
				reader := sdkmetric.NewManualReader()
				mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
				defer func() { _ = mp.Shutdown(context.Background()) }()
				backend := &probedLimiter{TokenBucket: ratelimit.NewTokenBucket()}
				gw := New(storagetest.Shared{Store: memstore.New()},
					WithObservability(sdktrace.NewTracerProvider(), mp),
					WithUpstreamRateLimitBackend(backend, tc.rate, int(tc.burst)),
					WithUpstreamInflight(1, 0), WithUpstreamFairQueuing(fair), WithUpstreamMaxWait(5*time.Second))
				creds := &limitedCredentials{creds: map[string]upstreamcred.Resolved{}}
				creds.set("c1", rateLimit(2, 1))
				gw.UpstreamCredentials = creds

				var mu sync.Mutex
				var held []int64
				waiting := make(chan struct{})
				backend.onWait = func(key string) {
					if !strings.HasPrefix(key, tc.prefix) || strings.Contains(key, ":t2:") {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					held = append(held, artifactSlotsHeld(gw))
					if len(held) == 2 {
						close(waiting)
					}
				}

				adapter := tokenOrderAdapter()
				call := mirrorCall(adapter, "r1", tc.credential)
				if _, err := CallUpstream(context.Background(), gw, call, noopCall); err != nil {
					t.Fatalf("the first call spends the burst: %v", err)
				}
				done := make(chan error, 1)
				go func() {
					_, err := CallUpstream(context.Background(), gw, call, noopCall)
					done <- err
				}()
				<-waiting

				other := mirrorCall(adapter, "r9", "")
				other.Principal = auth.Principal{TenantID: "t2"}
				if _, err := CallUpstream(context.Background(), gw, other, noopCall); err != nil {
					t.Fatalf("another tenant's call while the second waits for its token: %v, want the free slot", err)
				}
				if err := <-done; err != nil {
					t.Fatalf("the call that waited for its token: %v", err)
				}
				mu.Lock()
				defer mu.Unlock()
				for i, n := range held {
					if n != 0 {
						t.Errorf("token wait %d began with %d slots held, want none", i+1, n)
					}
				}
				if n := slotHeldWaits(t, reader); n != 0 {
					t.Errorf("slot_held_waiting = %d, want 0", n)
				}
				requireNoSlots(t, gw, "host:"+registry.HostKey(tokenOrderHost), upstreamTotalKey)
			})
		}
	}
}

// A call refused a slot gives back every token it took, so each bucket holds
// what it held before the call. A host with its own ceiling is not asked for a
// ceiling token before the slot at all.
func TestCallUpstream_ARefusedSlotGivesTheTokensBack(t *testing.T) {
	for _, fair := range []bool{true, false} {
		for _, tc := range []struct {
			name        string
			hostLimits  map[string]UpstreamHostLimit
			ceilingTook int
		}{
			{"the shared ceiling", nil, 1},
			{"the host's own ceiling", map[string]UpstreamHostLimit{tokenOrderHost: {RPS: 100, Burst: 100}}, 0},
		} {
			t.Run(fairName(fair)+"/"+tc.name, func(t *testing.T) {
				backend := newLedgerLimiter()
				opts := []Option{WithUpstreamRateLimitBackend(backend, 100, 100), WithUpstreamInflight(1, 0), WithUpstreamFairQueuing(fair)}
				if tc.hostLimits != nil {
					opts = append(opts, WithUpstreamHostLimits(tc.hostLimits))
				}
				gw := New(storagetest.Shared{Store: memstore.New()}, opts...)
				creds := &limitedCredentials{creds: map[string]upstreamcred.Resolved{}}
				creds.set("c1", rateLimit(100, 100))
				gw.UpstreamCredentials = creds
				adapter := tokenOrderAdapter()
				call := mirrorCall(adapter, "r1", "c1")

				hold := make(chan struct{})
				holding := make(chan error, 1)
				go func() {
					_, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (int, error) {
						<-hold
						return 0, nil
					})
					holding <- err
				}()
				waitUntil(t, "the first call holds the host's slot", func() bool { return artifactSlotsHeld(gw) == 1 })

				takenBefore, netBefore := backend.snapshot()
				if _, err := CallUpstream(context.Background(), gw, call, noopCall); !isBusy(err) {
					t.Fatalf("err = %v, want ErrUpstreamBusy past the host's slot", err)
				}
				takenAfter, netAfter := backend.snapshot()
				lb := gw.limiter.bucketsFor(UpstreamArtifact, "t1", gw.upstreamRateKey(call.Artifact, adapter), registry.HostKey(tokenOrderHost), credentialBudget{id: "c1"})
				for _, b := range []struct {
					key  string
					took int
				}{{lb.ownKey, 1}, {lb.tenantKey, 1}, {lb.ceilingKey, tc.ceilingTook}} {
					if got := takenAfter[b.key] - takenBefore[b.key]; got != b.took {
						t.Errorf("%s: the refused call took %d tokens, want %d", b.key, got, b.took)
					}
					if netAfter[b.key] != netBefore[b.key] {
						t.Errorf("%s: %d tokens held after the refusal, want %d as before it", b.key, netAfter[b.key], netBefore[b.key])
					}
				}

				close(hold)
				if err := <-holding; err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// With a host's own rps, its ceiling token is taken once a call holds a slot,
// so a developer's call arriving behind a CI burst goes out as soon as the
// dispatcher hands it a slot, not after every token the burst would have
// reserved on arrival.
func TestCallUpstream_AHostCeilingIsTakenInDispatcherOrder(t *testing.T) {
	const slots, burst = 4, 12 // the host's slots and a CI burst that fills its queue
	gw := New(storagetest.Shared{Store: memstore.New()},
		WithUpstreamInflight(slots, 10*time.Second),
		WithUpstreamHostLimits(map[string]UpstreamHostLimit{tokenOrderHost: {RPS: 20, Burst: 1}}))
	adapter := tokenOrderAdapter()
	ci, dev := mirrorCall(adapter, "r1", ""), mirrorCall(adapter, "r1", "")
	ci.Principal, dev.Principal = auth.Principal{TenantID: "ci"}, auth.Principal{TenantID: "dev"}

	var sent, started atomic.Int64
	count := func(context.Context, *registry.Credential) (int64, error) { return sent.Add(1), nil }
	var wg sync.WaitGroup
	errs := make(chan error, burst)
	for range burst {
		wg.Go(func() {
			started.Add(1)
			_, err := CallUpstream(context.Background(), gw, ci, count)
			errs <- err
		})
	}
	waitUntil(t, "the burst has arrived", func() bool { return started.Load() == burst })
	// Well under the 50 ms between tokens: the burst has queued wherever it
	// queues, and at most its first call has gone out.
	time.Sleep(10 * time.Millisecond)

	before := sent.Load()
	pos, err := CallUpstream(context.Background(), gw, dev, count)
	if err != nil {
		t.Fatalf("the developer's call: %v", err)
	}
	// Ahead of it: at most the burst's calls already holding a slot.
	if ahead := pos - before - 1; ahead > slots {
		t.Errorf("%d of the burst's calls went out between the developer's arrival and its own, want at most %d", ahead, slots)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a CI call: %v", err)
		}
	}
}

// slot_held_waiting counts a credential or tenant token wait begun by a
// caller that already holds a slot, as a content verifier's later request
// does.
func TestBeforeUpstream_CountsACallerTokenWaitBegunWithASlotHeld(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()
	gw := New(storagetest.Shared{Store: memstore.New()}, WithObservability(sdktrace.NewTracerProvider(), mp), WithUpstreamInflight(4, 0))
	call := mirrorCall(tokenOrderAdapter(), "r1", "")
	for _, holds := range []bool{false, true} {
		call.holdsSlot = holds
		_, _, release, err := gw.beforeUpstream(context.Background(), call)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	if n := slotHeldWaits(t, reader); n != 1 {
		t.Fatalf("slot_held_waiting = %d, want 1: the call made with a slot held", n)
	}
}
