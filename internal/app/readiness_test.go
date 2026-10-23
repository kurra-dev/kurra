package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePinger struct {
	calls atomic.Int32
	err   atomic.Pointer[error]
	// entered, if non-nil, receives once per ping; the ping then waits for
	// release to close (or for its context to end).
	entered chan struct{}
	release chan struct{}
	gotDL   atomic.Bool
}

func (f *fakePinger) setErr(err error) {
	if err == nil {
		f.err.Store(nil)
		return
	}
	f.err.Store(&err)
}

func (f *fakePinger) PingContext(ctx context.Context) error {
	f.calls.Add(1)
	if _, ok := ctx.Deadline(); ok {
		f.gotDL.Store(true)
	}
	if f.entered != nil {
		f.entered <- struct{}{}
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if e := f.err.Load(); e != nil {
		return *e
	}
	return ctx.Err()
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestReadiness(p pinger) (*readiness, *fakeClock) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	r := newReadiness(p)
	r.now = clk.now
	return r, clk
}

func TestReadiness_CacheWindow(t *testing.T) {
	p := &fakePinger{}
	r, clk := newTestReadiness(p)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if !r.Ready(ctx) {
			t.Fatalf("call %d: want ready", i)
		}
	}
	if got := p.calls.Load(); got != 1 {
		t.Fatalf("pings inside window = %d, want 1", got)
	}
	clk.advance(readinessCacheTTL - time.Millisecond)
	r.Ready(ctx)
	if got := p.calls.Load(); got != 1 {
		t.Fatalf("pings just before expiry = %d, want 1", got)
	}
	clk.advance(time.Millisecond)
	r.Ready(ctx)
	if got := p.calls.Load(); got != 2 {
		t.Fatalf("pings at expiry = %d, want 2", got)
	}
	if !p.gotDL.Load() {
		t.Fatal("ping context had no deadline")
	}
}

func TestReadiness_PingFailureIsCachedThenRecovers(t *testing.T) {
	p := &fakePinger{}
	p.setErr(errors.New("connection refused"))
	r, clk := newTestReadiness(p)
	ctx := context.Background()

	if r.Ready(ctx) || r.Ready(ctx) {
		t.Fatal("want unready while the ping fails")
	}
	if got := p.calls.Load(); got != 1 {
		t.Fatalf("failure not cached: pings = %d, want 1", got)
	}
	p.setErr(nil)
	if r.Ready(ctx) {
		t.Fatal("recovery must wait for the cached failure to expire")
	}
	clk.advance(readinessCacheTTL)
	if !r.Ready(ctx) {
		t.Fatal("want ready after recovery")
	}
}

func TestReadiness_DrainingIsStickyAndSkipsPing(t *testing.T) {
	p := &fakePinger{}
	r, clk := newTestReadiness(p)
	ctx := context.Background()
	if !r.Ready(ctx) {
		t.Fatal("want ready before drain")
	}
	r.beginDrain()
	clk.advance(time.Hour)
	if r.Ready(ctx) {
		t.Fatal("want unready once draining")
	}
	if got := p.calls.Load(); got != 1 {
		t.Fatalf("a draining process pinged: calls = %d, want 1", got)
	}
	r.beginDrain() // idempotent
	if r.Ready(ctx) {
		t.Fatal("drain must be sticky")
	}
}

func TestReadiness_PingTimeout(t *testing.T) {
	p := &fakePinger{release: make(chan struct{})} // never released
	r, _ := newTestReadiness(p)
	r.timeout = 20 * time.Millisecond
	start := time.Now()
	if r.Ready(context.Background()) {
		t.Fatal("a hung ping must report unready")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("ping not bounded: took %v", d)
	}
}

func TestReadiness_CallerCancellationDoesNotPoisonCache(t *testing.T) {
	p := &fakePinger{}
	r, _ := newTestReadiness(p)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if !r.Ready(cancelled) {
		t.Fatal("a cancelled caller must not turn a healthy database unready")
	}
	if !r.Ready(context.Background()) {
		t.Fatal("cached result was poisoned")
	}
}

func TestReadiness_SingleInflightPing(t *testing.T) {
	p := &fakePinger{entered: make(chan struct{}, 64), release: make(chan struct{})}
	r, _ := newTestReadiness(p)

	const callers = 32
	var wg sync.WaitGroup
	results := make([]bool, callers)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = r.Ready(context.Background())
		}()
	}
	<-p.entered                       // the one ping is in flight
	time.Sleep(20 * time.Millisecond) // let the other callers queue on the lock
	close(p.release)
	wg.Wait()

	if got := p.calls.Load(); got != 1 {
		t.Fatalf("pings = %d, want exactly 1 for %d concurrent callers", got, callers)
	}
	for i, ok := range results {
		if !ok {
			t.Fatalf("caller %d saw unready", i)
		}
	}
}

func TestReadiness_ConcurrentDrainRace(t *testing.T) {
	p := &fakePinger{}
	r := newReadiness(p)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				r.Ready(context.Background())
			}
		}()
	}
	r.beginDrain()
	wg.Wait()
	if r.Ready(context.Background()) {
		t.Fatal("want unready after drain")
	}
}
