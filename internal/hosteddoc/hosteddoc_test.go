package hosteddoc

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func builder(val string, size int, calls *atomic.Int64) func(context.Context) (string, int, error) {
	return func(context.Context) (string, int, error) {
		calls.Add(1)
		return val, size, nil
	}
}

func TestCacheKeepsOneVersionPerDocument(t *testing.T) {
	var c Cache[string]
	var calls atomic.Int64
	ctx := context.Background()
	k := Key{RegistryID: "r", Variant: "versions", Version: "1"}
	for range 3 {
		if v, err := c.Get(ctx, k, builder("v1", 10, &calls)); err != nil || v != "v1" {
			t.Fatalf("Get = %q, %v", v, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("built %d times, want once", calls.Load())
	}
	k2 := k
	k2.Version = "2"
	if v, _ := c.Get(ctx, k2, builder("v2", 10, &calls)); v != "v2" || calls.Load() != 2 {
		t.Fatalf("a new version = %q after %d builds", v, calls.Load())
	}
	if c.Len() != 1 || c.Bytes() != 10 {
		t.Fatalf("the old version is kept: %d documents, %d bytes", c.Len(), c.Bytes())
	}
	// Another variant or registry is another document.
	other := Key{RegistryID: "r", Variant: "names", Version: "2"}
	if v, _ := c.Get(ctx, other, builder("names", 5, &calls)); v != "names" || c.Len() != 2 {
		t.Fatalf("variant = %q, %d documents", v, c.Len())
	}
}

func TestCacheLimits(t *testing.T) {
	c := Cache[string]{MaxBytes: 100, MaxDoc: 60}
	var calls atomic.Int64
	ctx := context.Background()
	key := func(reg string) Key { return Key{RegistryID: reg, Variant: "d", Version: "1"} }
	c.Get(ctx, key("a"), builder("a", 50, &calls))
	c.Get(ctx, key("b"), builder("b", 40, &calls))
	c.Get(ctx, key("a"), builder("a", 50, &calls)) // a is now the most recent
	c.Get(ctx, key("c"), builder("c", 30, &calls)) // evicts b
	if c.Bytes() != 80 || c.Len() != 2 {
		t.Fatalf("%d documents, %d bytes", c.Len(), c.Bytes())
	}
	before := calls.Load()
	c.Get(ctx, key("a"), builder("a", 50, &calls))
	c.Get(ctx, key("b"), builder("b", 40, &calls))
	if calls.Load() != before+1 {
		t.Fatalf("a was evicted or b was kept: %d builds", calls.Load()-before)
	}
	// Too large to keep: built every time, never cached.
	for range 2 {
		if v, _ := c.Get(ctx, key("big"), builder("big", 61, &calls)); v != "big" {
			t.Fatal(v)
		}
	}
	if c.Bytes() > 100 {
		t.Fatalf("over budget: %d bytes", c.Bytes())
	}
	if _, ok := c.lookup(key("big")); ok {
		t.Fatal("a document over MaxDoc was cached")
	}
}

func TestCacheSharesOneBuild(t *testing.T) {
	var c Cache[string]
	var calls atomic.Int64
	release := make(chan struct{})
	build := func(context.Context) (string, int, error) {
		calls.Add(1)
		<-release
		return "doc", 3, nil
	}
	k := Key{RegistryID: "r", Variant: "d", Version: "7"}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if v, err := c.Get(context.Background(), k, build); err != nil || v != "doc" {
				t.Errorf("Get = %q, %v", v, err)
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("built %d times for 16 concurrent requests", calls.Load())
	}
}

func TestCacheErrorsAndCancellation(t *testing.T) {
	var c Cache[string]
	k := Key{RegistryID: "r", Variant: "d", Version: "1"}
	boom := errors.New("boom")
	if _, err := c.Get(context.Background(), k, func(context.Context) (string, int, error) { return "", 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if c.Len() != 0 {
		t.Fatal("a failed build was cached")
	}

	// A waiting request that goes away returns; the build finishes and is
	// kept for the next one.
	release := make(chan struct{})
	built := make(chan struct{})
	go func() {
		_, _ = c.Get(context.Background(), k, func(ctx context.Context) (string, int, error) {
			<-release
			if ctx.Err() != nil {
				t.Error("the build was cancelled")
			}
			defer close(built)
			return "doc", 3, nil
		})
	}()
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Get(ctx, k, func(context.Context) (string, int, error) { return "other", 5, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled waiter: err = %v", err)
	}
	close(release)
	<-built
	if v, err := c.Get(context.Background(), k, func(context.Context) (string, int, error) { return "rebuilt", 7, nil }); err != nil || v != "doc" {
		t.Fatalf("after the build: %q, %v", v, err)
	}
}
