package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// answeringMetadataAdapter answers the n-th FetchMetadata call (from 1) with
// answer, which may block.
type answeringMetadataAdapter struct {
	fakeAdapter
	calls  atomic.Int32
	answer func(ctx context.Context, n int32, etag string) (registry.MetadataResult, error)
}

func (f *answeringMetadataAdapter) FetchMetadata(ctx context.Context, _ registry.Artifact, _ *registry.Credential, etag string) (registry.MetadataResult, error) {
	return f.answer(ctx, f.calls.Add(1), etag)
}

func ok200(body string) registry.MetadataResult {
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(body), ETag: `"` + body + `"`}
}

// firstThen answers the first call with v1 and every later one with later.
func firstThen(later func(ctx context.Context) (registry.MetadataResult, error)) func(context.Context, int32, string) (registry.MetadataResult, error) {
	return func(ctx context.Context, n int32, _ string) (registry.MetadataResult, error) {
		if n == 1 {
			return ok200("v1"), nil
		}
		return later(ctx)
	}
}

var (
	freshPrincipal = auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	freshArtifact  = registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
)

// freshGateway is a gateway with the given freshness windows whose background
// work runs on the returned group, waited for when the test ends.
func freshGateway(t *testing.T, fresh, swr time.Duration, opts ...Option) (*Gateway, *safego.Group) {
	t.Helper()
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	opts = append([]Option{WithUpstreamRateLimit(0, 0), WithGoroutines(group), WithMetadataFreshness(fresh, swr)}, opts...)
	gw := New(storagetest.Shared{Store: memstore.New()}, opts...)
	t.Cleanup(func() { waitIdle(t, group) })
	return gw, group
}

func waitIdle(t *testing.T, group *safego.Group) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := group.Wait(ctx); err != nil {
		t.Fatalf("background work still running: %v", err)
	}
}

func freshKey() string { return freshPrincipal.TenantID + ":" + freshArtifact.CacheKey() }

// backdate makes the copy in memory look age old.
func backdate(t *testing.T, gw *Gateway, age time.Duration) {
	t.Helper()
	c, ok := gw.metaCache.get(freshKey())
	if !ok {
		t.Fatal("no copy in memory")
	}
	c.fetchedAt = time.Now().Add(-age)
	gw.metaCache.set(freshKey(), c)
}

func read(t *testing.T, gw *Gateway, adapter registry.Adapter) MetadataResponse {
	t.Helper()
	res, err := gw.FetchMetadataLiveStale(context.Background(), freshPrincipal, freshArtifact, adapter)
	if err != nil {
		t.Fatalf("FetchMetadataLiveStale: %v", err)
	}
	return res
}

func wantRead(t *testing.T, res MetadataResponse, body string, source MetadataSource) {
	t.Helper()
	if res.StatusCode != http.StatusOK || string(res.Body) != body || res.Source != source || res.Stale {
		t.Fatalf("got %d %q source=%v stale=%v, want 200 %q source=%v", res.StatusCode, res.Body, res.Source, res.Stale, body, source)
	}
}

func TestFetchMetadataLive_FreshCopyAsksNoUpstream(t *testing.T) {
	gw, _ := freshGateway(t, time.Minute, time.Minute)
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: func(context.Context, int32, string) (registry.MetadataResult, error) {
		return ok200("v1"), nil
	}}

	wantRead(t, read(t, gw, adapter), "v1", MetadataUpstream)
	for range 5 {
		res := read(t, gw, adapter)
		wantRead(t, res, "v1", MetadataFresh)
		if res.Age < 0 || res.Age > time.Minute {
			t.Fatalf("Age = %v", res.Age)
		}
	}
	if n := adapter.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
}

// Many readers of an expired copy all get it at once while exactly one
// background request revalidates it; once that lands, the new body is fresh.
func TestFetchMetadataLive_ExpiredCopyIsRevalidatedOnceInTheBackground(t *testing.T) {
	// Wait names the goroutines still running when its context has ended.
	var running bytes.Buffer
	group := safego.NewGroup(slog.New(slog.NewTextHandler(&running, nil)), nil)
	gw, _ := freshGateway(t, time.Minute, time.Minute, WithGoroutines(group))
	t.Cleanup(func() { waitIdle(t, group) })
	gate := make(chan struct{})
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(ctx context.Context) (registry.MetadataResult, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return registry.MetadataResult{}, ctx.Err()
		}
		return ok200("v2"), nil
	})}
	read(t, gw, adapter)
	backdate(t, gw, time.Minute+time.Second)

	const readers = 64
	results := make([]MetadataResponse, readers)
	errs := make([]error, readers)
	var wg sync.WaitGroup
	for i := range readers {
		wg.Go(func() {
			results[i], errs[i] = gw.FetchMetadataLiveStale(context.Background(), freshPrincipal, freshArtifact, adapter)
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("readers waited for the revalidation")
	}
	for i, res := range results {
		if errs[i] != nil {
			t.Fatalf("reader %d: %v", i, errs[i])
		}
		wantRead(t, res, "v1", MetadataRevalidating)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_ = group.Wait(ended)
	if n := strings.Count(running.String(), "cache.metadata_revalidate"); n != 1 {
		t.Fatalf("%d background revalidations running, want 1:\n%s", n, running.String())
	}

	close(gate)
	waitIdle(t, group)
	if n := adapter.calls.Load(); n != 2 {
		t.Fatalf("upstream calls = %d, want 2 (the first fetch and one revalidation)", n)
	}
	wantRead(t, read(t, gw, adapter), "v2", MetadataFresh)
	if n := adapter.calls.Load(); n != 2 {
		t.Fatalf("upstream calls = %d after the revalidation, want 2", n)
	}
}

func TestFetchMetadataLive_FailedBackgroundRevalidationKeepsTheCopy(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	for name, fail := range map[string]func(context.Context) (registry.MetadataResult, error){
		"503 answer": func(context.Context) (registry.MetadataResult, error) {
			return registry.MetadataResult{StatusCode: http.StatusServiceUnavailable}, nil
		},
		"throttled": func(context.Context) (registry.MetadataResult, error) {
			return registry.MetadataResult{}, &registry.ErrUpstreamStatus{StatusCode: http.StatusTooManyRequests}
		},
		"connection refused": func(context.Context) (registry.MetadataResult, error) {
			return registry.MetadataResult{}, refused
		},
		"other error": func(context.Context) (registry.MetadataResult, error) {
			return registry.MetadataResult{}, errors.New("boom")
		},
	} {
		t.Run(name, func(t *testing.T) {
			gw, group := freshGateway(t, time.Minute, time.Minute)
			adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(fail)}
			read(t, gw, adapter)
			backdate(t, gw, time.Minute+time.Second)

			wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
			waitIdle(t, group)
			if c, ok := gw.metaCache.get(freshKey()); !ok || string(c.body) != "v1" {
				t.Fatalf("copy after a failed revalidation: %q, %v, want v1 kept", c.body, ok)
			}
			// Still past its lifetime, so the next read tries again.
			wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
			waitIdle(t, group)
			if n := adapter.calls.Load(); n != 3 {
				t.Fatalf("upstream calls = %d, want 3", n)
			}
		})
	}
}

// A document the upstream no longer has is dropped by a background
// revalidation as by a foreground one, so the next read relays the 404.
func TestFetchMetadataLive_BackgroundGoneStatusDropsTheCopy(t *testing.T) {
	gw, group := freshGateway(t, time.Minute, time.Minute)
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(context.Context) (registry.MetadataResult, error) {
		return registry.MetadataResult{StatusCode: http.StatusNotFound}, nil
	})}
	read(t, gw, adapter)
	backdate(t, gw, time.Minute+time.Second)

	wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
	waitIdle(t, group)
	if gw.MetadataCached(freshPrincipal, freshArtifact) {
		t.Fatal("a 404 left the copy in memory")
	}
	if res := read(t, gw, adapter); res.StatusCode != http.StatusNotFound || res.Source != MetadataUpstream {
		t.Fatalf("after the 404: %d source=%v, want the upstream's 404", res.StatusCode, res.Source)
	}
}

func TestFetchMetadataLive_PastTheStaleWindowRevalidatesInTheForeground(t *testing.T) {
	gw, _ := freshGateway(t, time.Minute, time.Minute)
	gate := make(chan struct{})
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(context.Context) (registry.MetadataResult, error) {
		<-gate
		return ok200("v2"), nil
	})}
	read(t, gw, adapter)
	backdate(t, gw, 2*time.Minute+time.Second)

	got := make(chan MetadataResponse, 1)
	go func() {
		res, _ := gw.FetchMetadataLiveStale(context.Background(), freshPrincipal, freshArtifact, adapter)
		got <- res
	}()
	select {
	case res := <-got:
		t.Fatalf("answered %q before the upstream did", res.Body)
	case <-time.After(50 * time.Millisecond):
	}
	close(gate)
	wantRead(t, <-got, "v2", MetadataUpstream)
}

// Without WithMetadataFreshness every read asks the upstream, conditionally.
func TestFetchMetadataLive_NoFreshnessAsksEveryTime(t *testing.T) {
	gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0))
	var etags []string
	var mu sync.Mutex
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: func(_ context.Context, n int32, etag string) (registry.MetadataResult, error) {
		mu.Lock()
		etags = append(etags, etag)
		mu.Unlock()
		if n == 1 {
			res := ok200("v1")
			res.CacheControl = "max-age=600"
			return res, nil
		}
		return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true}, nil
	}}
	for range 3 {
		wantRead(t, read(t, gw, adapter), "v1", MetadataUpstream)
	}
	if n := adapter.calls.Load(); n != 3 {
		t.Fatalf("upstream calls = %d, want 3", n)
	}
	if etags[1] != `"v1"` || etags[2] != `"v1"` {
		t.Fatalf("revalidations sent %q, want the cached ETag", etags[1:])
	}
}

func TestFetchMetadataLive_UpstreamCacheControlBoundsTheLifetime(t *testing.T) {
	for _, tt := range []struct {
		cacheControl string
		fresh, swr   time.Duration
	}{
		{"", time.Minute, time.Minute},
		{"public, max-age=5", 5 * time.Second, 5 * time.Second},
		{"max-age=600", time.Minute, time.Minute},
		{"no-store", 0, 0},
	} {
		t.Run(tt.cacheControl, func(t *testing.T) {
			gw, _ := freshGateway(t, time.Minute, time.Minute)
			adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: func(context.Context, int32, string) (registry.MetadataResult, error) {
				res := ok200("v1")
				res.CacheControl = tt.cacheControl
				return res, nil
			}}
			read(t, gw, adapter)
			c, _ := gw.metaCache.get(freshKey())
			if c.fresh != tt.fresh || c.swr != tt.swr {
				t.Fatalf("lifetime = %v + %v, want %v + %v", c.fresh, c.swr, tt.fresh, tt.swr)
			}
			read(t, gw, adapter)
			want := int32(1)
			if tt.fresh == 0 {
				want = 2
			}
			if n := adapter.calls.Load(); n != want {
				t.Fatalf("upstream calls = %d, want %d", n, want)
			}
		})
	}
}

// A 304 renews the copy; it changes the lifetime only when it carries caching
// headers of its own.
func TestFetchMetadataLive_NotModifiedRenewsTheCopy(t *testing.T) {
	for _, tt := range []struct {
		name         string
		cacheControl string
		fresh        time.Duration
	}{
		{"no headers", "", 5 * time.Second},
		{"no-cache", "no-cache", 0},
		{"longer max-age", "max-age=30", 30 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gw, group := freshGateway(t, time.Minute, time.Minute)
			adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: func(_ context.Context, n int32, _ string) (registry.MetadataResult, error) {
				if n == 1 {
					res := ok200("v1")
					res.CacheControl = "max-age=5"
					return res, nil
				}
				return registry.MetadataResult{StatusCode: http.StatusNotModified, NotModified: true, CacheControl: tt.cacheControl}, nil
			}}
			read(t, gw, adapter)
			backdate(t, gw, 6*time.Second)
			wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
			waitIdle(t, group)
			c, _ := gw.metaCache.get(freshKey())
			if c.fresh != tt.fresh || time.Since(c.fetchedAt) > time.Second {
				t.Fatalf("after the 304: fresh = %v, fetched %v ago; want %v, just now", c.fresh, time.Since(c.fetchedAt), tt.fresh)
			}
		})
	}
}

// A copy that is dropped, or asked for revalidated, is fetched again however
// fresh it was.
func TestFetchMetadataLive_DroppedOrForcedCopyAsksTheUpstream(t *testing.T) {
	t.Run("dropped", func(t *testing.T) {
		gw, _ := freshGateway(t, time.Minute, time.Minute)
		adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(context.Context) (registry.MetadataResult, error) {
			return ok200("v2"), nil
		})}
		read(t, gw, adapter)
		gw.metaCache.delete(freshKey())
		wantRead(t, read(t, gw, adapter), "v2", MetadataUpstream)
	})
	t.Run("forced", func(t *testing.T) {
		gw, _ := freshGateway(t, time.Minute, time.Minute)
		adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(context.Context) (registry.MetadataResult, error) {
			return registry.MetadataResult{StatusCode: http.StatusNotFound}, nil
		})}
		read(t, gw, adapter)
		res, err := gw.fetchMetadataRevalidated(context.Background(), freshPrincipal, freshArtifact, adapter)
		if err != nil || res.StatusCode != http.StatusNotFound {
			t.Fatalf("forced revalidation: %d, %v, want the upstream's 404", res.StatusCode, err)
		}
		if gw.MetadataCached(freshPrincipal, freshArtifact) {
			t.Fatal("the 404 left the fresh copy in memory")
		}
	})
}

// Stopping the gateway cancels a running background revalidation, keeps the
// copy, and starts no more.
func TestFetchMetadataLive_StopCancelsBackgroundRevalidation(t *testing.T) {
	stopCtx, stop := context.WithCancel(context.Background())
	defer stop()
	gw, group := freshGateway(t, time.Minute, time.Minute, WithStopContext(stopCtx))
	started := make(chan struct{})
	adapter := &answeringMetadataAdapter{fakeAdapter: fakeAdapter{name: "npm"}, answer: firstThen(func(ctx context.Context) (registry.MetadataResult, error) {
		close(started)
		<-ctx.Done()
		return registry.MetadataResult{}, ctx.Err()
	})}
	read(t, gw, adapter)
	backdate(t, gw, time.Minute+time.Second)

	wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
	<-started
	stop()
	waitIdle(t, group)
	if !gw.MetadataCached(freshPrincipal, freshArtifact) {
		t.Fatal("a cancelled revalidation dropped the copy")
	}
	wantRead(t, read(t, gw, adapter), "v1", MetadataRevalidating)
	waitIdle(t, group)
	if n := adapter.calls.Load(); n != 2 {
		t.Fatalf("upstream calls = %d, want 2: none after the stop", n)
	}
}

func TestMetadataLifetime(t *testing.T) {
	const fresh, swr = time.Minute, time.Minute
	for _, tt := range []struct {
		name       string
		res        registry.MetadataResult
		fresh, swr time.Duration
	}{
		{"no header", registry.MetadataResult{}, fresh, swr},
		{"shorter max-age wins", registry.MetadataResult{CacheControl: "public, max-age=10"}, 10 * time.Second, 10 * time.Second},
		{"longer max-age does not", registry.MetadataResult{CacheControl: "max-age=3600"}, fresh, swr},
		{"s-maxage over max-age", registry.MetadataResult{CacheControl: "max-age=5, s-maxage=20"}, 20 * time.Second, 20 * time.Second},
		{"Age counts against max-age", registry.MetadataResult{CacheControl: "max-age=30", Age: "25"}, 5 * time.Second, 5 * time.Second},
		{"Age past max-age", registry.MetadataResult{CacheControl: "max-age=30", Age: "90"}, 0, 0},
		{"max-age 0", registry.MetadataResult{CacheControl: "max-age=0"}, 0, 0},
		{"invalid max-age", registry.MetadataResult{CacheControl: "max-age=soon"}, 0, 0},
		{"quoted max-age", registry.MetadataResult{CacheControl: `max-age="15"`}, 15 * time.Second, 15 * time.Second},
		{"no-cache", registry.MetadataResult{CacheControl: "no-cache"}, 0, 0},
		{"no-cache with a field", registry.MetadataResult{CacheControl: `no-cache="Set-Cookie", max-age=30`}, 0, 0},
		{"no-store", registry.MetadataResult{CacheControl: "No-Store"}, 0, 0},
		{"private", registry.MetadataResult{CacheControl: "private, max-age=300"}, 0, 0},
		{"must-revalidate, max-age 0", registry.MetadataResult{CacheControl: "must-revalidate, max-age=0"}, 0, 0},
		{"must-revalidate", registry.MetadataResult{CacheControl: "max-age=30, must-revalidate"}, 30 * time.Second, 0},
		{"proxy-revalidate", registry.MetadataResult{CacheControl: "proxy-revalidate"}, fresh, 0},
		{"adapter asks every request", registry.MetadataResult{CacheControl: "max-age=300", RevalidateEveryRequest: true}, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gotFresh, gotSWR := metadataLifetime(fresh, swr, tt.res)
			if gotFresh != tt.fresh || gotSWR != tt.swr {
				t.Fatalf("metadataLifetime = %v, %v, want %v, %v", gotFresh, gotSWR, tt.fresh, tt.swr)
			}
		})
	}
	if f, s := metadataLifetime(0, swr, registry.MetadataResult{}); f != 0 || s != 0 {
		t.Fatalf("freshness off: %v, %v, want 0, 0", f, s)
	}
	if f, s := metadataLifetime(fresh, 0, registry.MetadataResult{}); f != fresh || s != 0 {
		t.Fatalf("no stale window: %v, %v, want %v, 0", f, s, fresh)
	}
}
