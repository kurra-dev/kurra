package tenancy

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedTenants answers GetTenant with the settings it held when the read
// began, after waiting on gate, and counts the reads.
type gatedTenants struct {
	Store
	mu       sync.Mutex
	settings map[string]any
	err      error
	reads    atomic.Int64
	gate     chan struct{}
	entered  chan struct{}
}

func (g *gatedTenants) set(settings map[string]any) {
	g.mu.Lock()
	g.settings = settings
	g.mu.Unlock()
}

func (g *gatedTenants) GetTenant(_ context.Context, id string) (Tenant, error) {
	g.reads.Add(1)
	g.mu.Lock()
	settings, err := g.settings, g.err
	g.mu.Unlock()
	g.entered <- struct{}{}
	<-g.gate
	return Tenant{ID: id, OrganizationID: "o1", Settings: settings}, err
}

func newGated(settings map[string]any) *gatedTenants {
	return &gatedTenants{settings: settings, gate: make(chan struct{}), entered: make(chan struct{}, 8)}
}

// Lookups that all miss at once share one read.
func TestCachedEffectiveSettings_ConcurrentMissesShareOneRead(t *testing.T) {
	tenants := newGated(map[string]any{"k": "v"})
	c := NewCachedEffectiveSettings(tenants, staticOrgs{})
	const callers = 32
	var wg sync.WaitGroup
	var started atomic.Int64
	for range callers {
		wg.Go(func() {
			started.Add(1)
			if got, err := c.EffectiveSettings(context.Background(), "t1"); err != nil || got["k"] != "v" {
				t.Errorf("EffectiveSettings = %v, %v", got, err)
			}
		})
	}
	<-tenants.entered
	for started.Load() < callers {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	close(tenants.gate)
	wg.Wait()
	if n := tenants.reads.Load(); n != 1 {
		t.Fatalf("reads = %d for %d concurrent misses, want 1", n, callers)
	}
}

// An invalidation that lands while a read runs: the lookups already waiting
// get what it read, a lookup after the invalidation reads again and sees the
// change, and the old read is never cached.
func TestCachedEffectiveSettings_InvalidationDuringASharedRead(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate func(c *CachedEffectiveSettings)
	}{
		{"Invalidate", func(c *CachedEffectiveSettings) { c.Invalidate("t1") }},
		{"InvalidateAll", func(c *CachedEffectiveSettings) { c.InvalidateAll() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenants := newGated(map[string]any{"k": "old"})
			c := NewCachedEffectiveSettings(tenants, staticOrgs{})
			ctx := context.Background()

			before := make(chan map[string]any, 1)
			go func() {
				got, _ := c.EffectiveSettings(ctx, "t1")
				before <- got
			}()
			<-tenants.entered
			tenants.set(map[string]any{"k": "new"})
			tc.invalidate(c)

			after := make(chan map[string]any, 1)
			go func() {
				got, _ := c.EffectiveSettings(ctx, "t1")
				after <- got
			}()
			<-tenants.entered
			close(tenants.gate)

			if got := <-before; got["k"] != "old" {
				t.Fatalf("the lookup from before the invalidation = %v", got)
			}
			if got := <-after; got["k"] != "new" {
				t.Fatalf("the lookup after the invalidation = %v, want the new value", got)
			}
			if got, _ := c.EffectiveSettings(ctx, "t1"); got["k"] != "new" {
				t.Fatalf("cached = %v, want the new value", got)
			}
			if n := tenants.reads.Load(); n != 2 {
				t.Fatalf("reads = %d, want 2", n)
			}
		})
	}
}

// A failed read is shared by the lookups waiting on it and not cached.
func TestCachedEffectiveSettings_SharedFailureIsNotCached(t *testing.T) {
	tenants := newGated(nil)
	tenants.err = errors.New("database down")
	close(tenants.gate)
	c := NewCachedEffectiveSettings(tenants, staticOrgs{})
	if _, err := c.Floors(context.Background(), "t1"); err == nil {
		t.Fatal("Floors after a failed read = nil error")
	}
	tenants.mu.Lock()
	tenants.err, tenants.settings = nil, map[string]any{"k": "v"}
	tenants.mu.Unlock()
	if got, err := c.EffectiveSettings(context.Background(), "t1"); err != nil || got["k"] != "v" {
		t.Fatalf("after recovery = %v, %v", got, err)
	}
}

// A lookup whose caller gives up returns at once; the read it began still
// fills the cache.
func TestCachedEffectiveSettings_CallerCancelDoesNotAbandonTheRead(t *testing.T) {
	tenants := newGated(map[string]any{"k": "v"})
	c := NewCachedEffectiveSettings(tenants, staticOrgs{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.EffectiveSettings(ctx, "t1")
		done <- err
	}()
	<-tenants.entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	close(tenants.gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := c.LastKnown("t1"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the read never filled the cache")
		}
		time.Sleep(time.Millisecond)
	}
	if got, err := c.EffectiveSettings(context.Background(), "t1"); err != nil || got["k"] != "v" || tenants.reads.Load() != 1 {
		t.Fatalf("= %v, %v after %d reads; want the cached value", got, err, tenants.reads.Load())
	}
}
