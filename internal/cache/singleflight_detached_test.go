package cache

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/safego"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// gateAdapter holds every file body and metadata answer until release is
// closed or the context it was fetched with ends.
type gateAdapter struct {
	release chan struct{}
	calls   atomic.Int32
}

func newGateAdapter() *gateAdapter { return &gateAdapter{release: make(chan struct{})} }

func (a *gateAdapter) Name() string { return "npm" }

func (a *gateAdapter) Fetch(ctx context.Context, _ registry.Artifact) (io.ReadCloser, error) {
	a.calls.Add(1)
	return &gateBody{ctx: ctx, a: a}, nil
}

func (a *gateAdapter) FetchMetadata(ctx context.Context, _ registry.Artifact, _ *registry.Credential, _ string) (registry.MetadataResult, error) {
	a.calls.Add(1)
	select {
	case <-a.release:
	case <-ctx.Done():
		return registry.MetadataResult{}, ctx.Err()
	}
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(`{"name":"left-pad"}`), ContentType: "application/json"}, nil
}

type gateBody struct {
	ctx  context.Context
	a    *gateAdapter
	sent bool
}

func (b *gateBody) Read(p []byte) (int, error) {
	select {
	case <-b.a.release:
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
	if b.sent {
		return 0, io.EOF
	}
	b.sent = true
	return copy(p, "tarball"), nil
}

func (b *gateBody) Close() error { return nil }

// detachedGateway is a gateway whose fills run on a group the test can wait
// for, stopped when stop ends.
func detachedGateway(t *testing.T, store *memstore.Store, stop context.Context) (*Gateway, *safego.Group) {
	t.Helper()
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	gw := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0), WithGoroutines(group), WithFillStopContext(stop))
	return gw, group
}

// noGoroutineLeak fails t if, once fn has run and every fill has ended, more
// goroutines are left than before it.
func noGoroutineLeak(t *testing.T, group *safego.Group, fn func()) {
	t.Helper()
	before := runtime.NumGoroutine()
	fn()
	waitIdle(t, group)
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			t.Fatalf("goroutines: %d before, %d after\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(time.Millisecond)
	}
}

func returnsWithin(t *testing.T, what string, ch <-chan fetchResult) fetchResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return", what)
		return fetchResult{}
	}
}

// The request that started a fill can leave without holding it: it returns at
// once, and the others still get the file from that one upstream call.
func TestDeliver_TheFirstCallerLeavesAndTheFillCarriesOn(t *testing.T) {
	store := memstore.New()
	gw, group := detachedGateway(t, store, context.Background())
	adapter := newGateAdapter()

	noGoroutineLeak(t, group, func() {
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		first := fetchAsync(gw, adapter, firstCtx)
		waitUntil(t, "the upstream is called", func() bool { return adapter.calls.Load() == 1 })
		followers := make([]<-chan fetchResult, 8)
		for i := range followers {
			followers[i] = fetchAsync(gw, adapter, context.Background())
		}
		time.Sleep(20 * time.Millisecond) // let the followers join

		cancelFirst()
		if r := returnsWithin(t, "the cancelled first caller", first); !errors.Is(r.err, context.Canceled) {
			t.Fatalf("first caller: body=%q err=%v, want its own cancellation", r.body, r.err)
		}

		close(adapter.release)
		for i, ch := range followers {
			if r := returnsWithin(t, "a follower", ch); r.err != nil || string(r.body) != "tarball" {
				t.Fatalf("follower %d: body=%q err=%v", i, r.body, r.err)
			}
		}
	})
	if n := adapter.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
}

// A fill every request has left still runs to the end and stores the file, so
// the next request is a hit.
func TestDeliver_AFillEveryCallerLeftStillStoresTheFile(t *testing.T) {
	store := memstore.New()
	gw, group := detachedGateway(t, store, context.Background())
	adapter := newGateAdapter()

	noGoroutineLeak(t, group, func() {
		ctx, cancel := context.WithCancel(context.Background())
		callers := make([]<-chan fetchResult, 5)
		callers[0] = fetchAsync(gw, adapter, ctx)
		waitUntil(t, "the upstream is called", func() bool { return adapter.calls.Load() == 1 })
		for i := 1; i < len(callers); i++ {
			callers[i] = fetchAsync(gw, adapter, ctx)
		}
		time.Sleep(20 * time.Millisecond)

		cancel()
		for _, ch := range callers {
			if r := returnsWithin(t, "a cancelled caller", ch); !errors.Is(r.err, context.Canceled) {
				t.Fatalf("body=%q err=%v, want the caller's own cancellation", r.body, r.err)
			}
		}
		close(adapter.release)
	})

	if store.Len() != 1 {
		t.Fatalf("stored objects = %d, want 1", store.Len())
	}
	rc, hit, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	if !hit || adapter.calls.Load() != 1 {
		t.Fatalf("hit=%v upstream calls=%d, want a hit after 1 call", hit, adapter.calls.Load())
	}
}

// Ending the fill stop context stops a fill in the middle: its callers get
// ErrFillStopped, nothing is stored, and the key is free again.
func TestDeliver_TheFillStopContextStopsAFillMidway(t *testing.T) {
	store := memstore.New()
	stop, stopFills := context.WithCancel(context.Background())
	gw, group := detachedGateway(t, store, stop)
	adapter := newGateAdapter()

	noGoroutineLeak(t, group, func() {
		first := fetchAsync(gw, adapter, context.Background())
		waitUntil(t, "the upstream is called", func() bool { return adapter.calls.Load() == 1 })
		follower := fetchAsync(gw, adapter, context.Background())
		time.Sleep(20 * time.Millisecond)

		stopFills()
		for _, ch := range []<-chan fetchResult{first, follower} {
			if r := returnsWithin(t, "a caller of the stopped fill", ch); !errors.Is(r.err, ErrFillStopped) {
				t.Fatalf("body=%q err=%v, want ErrFillStopped", r.body, r.err)
			}
		}
	})
	close(adapter.release)
	if store.Len() != 0 {
		t.Fatalf("a stopped fill left %d object(s)", store.Len())
	}
	if _, ok := gw.inflight.calls.Load(storageKey(robustnessPrincipal, robustnessArtifact)); ok {
		t.Fatal("the stopped fill still holds its key")
	}
}

// A fill started after the fill stop context ended starts already stopped.
func TestDeliver_AFillAfterTheStopEndsAtOnce(t *testing.T) {
	stop, stopFills := context.WithCancel(context.Background())
	stopFills()
	store := memstore.New()
	gw, group := detachedGateway(t, store, stop)
	adapter := newGateAdapter()
	defer close(adapter.release)

	r := returnsWithin(t, "a fill after the stop", fetchAsync(gw, adapter, context.Background()))
	if !errors.Is(r.err, ErrFillStopped) {
		t.Fatalf("body=%q err=%v, want ErrFillStopped", r.body, r.err)
	}
	waitIdle(t, group)
	if store.Len() != 0 {
		t.Fatalf("a stopped fill left %d object(s)", store.Len())
	}
}

// A panic in a coalesced call gives every caller an error, frees the key, and
// is recovered on the group's goroutine rather than any caller's.
func TestSingleflightGroup_APanicFailsEveryCallerAndFreesTheKey(t *testing.T) {
	group := safego.NewGroup(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	sf := newSingleflightGroupOn(func(ctx context.Context, fn func(context.Context)) {
		goDetached(group, "test", context.Background(), ctx, fn)
	})

	noGoroutineLeak(t, group, func() {
		entered := make(chan struct{})
		release := make(chan struct{})
		const callers = 6
		errs := make(chan error, callers)
		var wg sync.WaitGroup
		wg.Go(func() {
			errs <- sf.Do("k", func() error {
				close(entered)
				<-release
				panic("boom")
			})
		})
		<-entered
		for range callers - 1 {
			wg.Go(func() { errs <- sf.Do("k", func() error { return nil }) })
		}
		time.Sleep(20 * time.Millisecond)
		close(release)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err == nil {
				t.Fatal("a caller of a panicked call got no error")
			}
		}
	})

	ran := false
	if err := sf.Do("k", func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("a call after the panic: ran=%v err=%v", ran, err)
	}
}

// Every caller waits on its own context, the first one included.
func TestSingleflightGroup_TheFirstCallerWaitsOnItsOwnContext(t *testing.T) {
	sf := newSingleflightGroup()
	release := make(chan struct{})
	fnCtxErr := make(chan error, 1)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- sf.DoCtx(ctx, "k", func(fnCtx context.Context) error {
			<-release
			fnCtxErr <- fnCtx.Err()
			return nil
		})
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want the caller's cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the first caller is held by the call it started")
	}
	close(release)
	if err := <-fnCtxErr; err != nil {
		t.Fatalf("the call's context ended with its first caller: %v", err)
	}
}

// The same holds for live metadata: the request that started the fetch can
// leave, and the others get the document from one upstream call.
func TestFetchMetadataLive_TheFirstCallerLeavesAndTheFetchCarriesOn(t *testing.T) {
	gw, group := detachedGateway(t, memstore.New(), context.Background())
	adapter := newGateAdapter()
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
	fetch := func(ctx context.Context) <-chan fetchResult {
		out := make(chan fetchResult, 1)
		go func() {
			res, err := gw.FetchMetadataLiveStale(ctx, robustnessPrincipal, art, adapter)
			out <- fetchResult{body: res.Body, err: err}
		}()
		return out
	}

	noGoroutineLeak(t, group, func() {
		firstCtx, cancelFirst := context.WithCancel(context.Background())
		first := fetch(firstCtx)
		waitUntil(t, "the upstream is called", func() bool { return adapter.calls.Load() == 1 })
		followers := []<-chan fetchResult{fetch(context.Background()), fetch(context.Background())}
		time.Sleep(20 * time.Millisecond)

		cancelFirst()
		if r := returnsWithin(t, "the cancelled first caller", first); !errors.Is(r.err, context.Canceled) {
			t.Fatalf("first caller: err=%v, want its own cancellation", r.err)
		}
		close(adapter.release)
		for _, ch := range followers {
			if r := returnsWithin(t, "a follower", ch); r.err != nil || string(r.body) != `{"name":"left-pad"}` {
				t.Fatalf("follower: body=%q err=%v", r.body, r.err)
			}
		}
	})
	if n := adapter.calls.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
}

// Ending the fill stop context stops a live metadata fetch too, and a stopped
// fetch opens no backoff window: it is no answer from the upstream.
func TestFetchMetadataLive_TheFillStopContextStopsTheFetch(t *testing.T) {
	stop, stopFills := context.WithCancel(context.Background())
	gw, group := detachedGateway(t, memstore.New(), stop)
	adapter := newGateAdapter()
	defer close(adapter.release)
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}
	out := make(chan error, 1)
	go func() {
		_, err := gw.FetchMetadataLiveThrottled(context.Background(), robustnessPrincipal, art, adapter)
		out <- err
	}()
	waitUntil(t, "the upstream is called", func() bool { return adapter.calls.Load() == 1 })
	stopFills()
	select {
	case err := <-out:
		if !errors.Is(err, ErrFillStopped) {
			t.Fatalf("err = %v, want ErrFillStopped", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stopped fetch did not end")
	}
	waitIdle(t, group)
	if left, _, open := gw.backoff.remaining(gw.upstreamRateKey(art, adapter), time.Now()); open {
		t.Fatalf("a stopped fetch opened a backoff window of %v", left)
	}
}

// A call that fails on its own while the stop context is still live keeps its
// own error.
func TestSingleflightGroup_OnlyTheStopMakesErrFillStopped(t *testing.T) {
	sf := newSingleflightGroup()
	if err := sf.Do("k", func() error { return errBoom }); !errors.Is(err, errBoom) || errors.Is(err, ErrFillStopped) {
		t.Fatalf("err = %v, want errBoom", err)
	}
	if !errors.Is(ErrFillStopped, context.Canceled) {
		t.Fatal("ErrFillStopped must match context.Canceled")
	}
}
