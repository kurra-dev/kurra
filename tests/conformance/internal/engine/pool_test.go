package engine

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// fakePool returns a pool whose stacks are inert zero values.
func fakePool(max int, keep bool) (*pool, *atomic.Int32) {
	var started atomic.Int32
	p := newPool(RunOptions{Parallel: max, Keep: keep})
	p.startFn = func(context.Context, stack.Profile, []string, *recorder) (*stack.Stack, error) {
		started.Add(1)
		return &stack.Stack{}, nil
	}
	return p, &started
}

var (
	defaultProfile, _    = stack.ProfileByName("default")
	enterpriseProfile, _ = stack.ProfileByName("enterprise")
)

func TestPoolReusesAStackForTheSameProfile(t *testing.T) {
	p, started := fakePool(2, false)
	ctx := context.Background()

	a, err := p.acquire(ctx, defaultProfile, []string{"h"}, &recorder{})
	if err != nil {
		t.Fatal(err)
	}
	p.release(ctx, a, true)
	b, err := p.acquire(ctx, defaultProfile, []string{"h"}, &recorder{})
	if err != nil {
		t.Fatal(err)
	}
	if b != a || started.Load() != 1 {
		t.Fatalf("stack not reused: same=%v started=%d", b == a, started.Load())
	}
}

func TestPoolKeysOnProfileAndCanaryHosts(t *testing.T) {
	p, started := fakePool(4, false)
	ctx := context.Background()
	a, _ := p.acquire(ctx, defaultProfile, []string{"h"}, &recorder{})
	p.release(ctx, a, true)
	for _, c := range []struct {
		profile stack.Profile
		hosts   []string
	}{{enterpriseProfile, []string{"h"}}, {defaultProfile, []string{"other"}}} {
		l, _ := p.acquire(ctx, c.profile, c.hosts, &recorder{})
		if l == a {
			t.Errorf("a %s/%v cell was handed a stack built for default/[h]", c.profile.Name, c.hosts)
		}
	}
	if started.Load() != 3 {
		t.Errorf("started %d stacks, want 3", started.Load())
	}
}

func TestPoolReplacesAnIdleStackOfAnotherKindWhenFull(t *testing.T) {
	p, started := fakePool(1, false)
	ctx := context.Background()
	a, _ := p.acquire(ctx, defaultProfile, nil, &recorder{})
	p.release(ctx, a, true)

	b, err := p.acquire(ctx, enterpriseProfile, nil, &recorder{})
	if err != nil || b == a {
		t.Fatalf("acquire = %v, %v; want a new stack replacing the idle one", b, err)
	}
	if started.Load() != 2 || p.total != 1 {
		t.Fatalf("started=%d total=%d, want 2 started and 1 live", started.Load(), p.total)
	}
}

func TestPoolBlocksWhileEveryStackIsBusy(t *testing.T) {
	p, _ := fakePool(1, false)
	ctx := context.Background()
	a, _ := p.acquire(ctx, defaultProfile, nil, &recorder{})

	got := make(chan *lease, 1)
	go func() {
		l, _ := p.acquire(ctx, defaultProfile, nil, &recorder{})
		got <- l
	}()
	select {
	case <-got:
		t.Fatal("acquire returned while the only stack was leased")
	case <-time.After(150 * time.Millisecond):
	}
	p.release(ctx, a, true)
	select {
	case l := <-got:
		if l != a {
			t.Error("the waiter should receive the released stack")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("acquire did not wake after release")
	}
}

func TestPoolDropsUnhealthyStacksAndNeverReusesWhenKeeping(t *testing.T) {
	for name, tc := range map[string]struct {
		keep, healthy bool
	}{"unhealthy": {false, false}, "keep": {true, true}} {
		t.Run(name, func(t *testing.T) {
			p, started := fakePool(1, tc.keep)
			ctx := context.Background()
			a, _ := p.acquire(ctx, defaultProfile, nil, &recorder{})
			p.release(ctx, a, tc.healthy)
			if p.total != 0 || len(p.idle) != 0 {
				t.Fatalf("total=%d idle=%d, want the stack gone", p.total, len(p.idle))
			}
			b, _ := p.acquire(ctx, defaultProfile, nil, &recorder{})
			if b == a || started.Load() != 2 {
				t.Fatal("a discarded stack was reused")
			}
		})
	}
}

func TestPoolFailedStartFreesItsSlot(t *testing.T) {
	p := newPool(RunOptions{Parallel: 1})
	boom := errors.New("docker is down")
	p.startFn = func(context.Context, stack.Profile, []string, *recorder) (*stack.Stack, error) { return nil, boom }
	if _, err := p.acquire(context.Background(), defaultProfile, nil, &recorder{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if p.total != 0 {
		t.Fatalf("total = %d after a failed start", p.total)
	}
}

func TestPoolConcurrentUseNeverExceedsMax(t *testing.T) {
	p, started := fakePool(3, false)
	ctx := context.Background()
	var wg sync.WaitGroup
	var live, peak atomic.Int32
	for range 12 {
		wg.Go(func() {
			l, err := p.acquire(ctx, defaultProfile, nil, &recorder{})
			if err != nil {
				return
			}
			n := live.Add(1)
			for {
				old := peak.Load()
				if n <= old || peak.CompareAndSwap(old, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			live.Add(-1)
			p.release(ctx, l, true)
		})
	}
	wg.Wait()
	if peak.Load() > 3 || started.Load() > 3 {
		t.Fatalf("peak leases %d, stacks started %d; both must stay within 3", peak.Load(), started.Load())
	}
}
