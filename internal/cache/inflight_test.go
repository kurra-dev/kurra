package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// heldAdapter answers each fetch at once with a body that sends nothing until
// release is closed, so a test controls how long each body stays open.
type heldAdapter struct {
	release chan struct{}
	fetches atomic.Int32
	// panicFetch and panicRead make Fetch, or the body's first read, panic.
	panicFetch, panicRead bool
}

func newHeldAdapter() *heldAdapter { return &heldAdapter{release: make(chan struct{})} }

func (a *heldAdapter) Name() string { return "npm" }

func (a *heldAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	if a.panicFetch {
		panic("fetch exploded")
	}
	a.fetches.Add(1)
	return &heldBody{a: a}, nil
}

func (a *heldAdapter) FetchMetadata(context.Context, registry.Artifact, *registry.Credential, string) (registry.MetadataResult, error) {
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte("{}")}, nil
}

type heldBody struct {
	a    *heldAdapter
	sent bool
}

func (b *heldBody) Read(p []byte) (int, error) {
	<-b.a.release
	if b.a.panicRead {
		panic("read exploded")
	}
	if b.sent {
		return 0, io.EOF
	}
	b.sent = true
	return copy(p, "tarball"), nil
}

func (b *heldBody) Close() error { return nil }

func inflightGateway(perHost, perTenant int, wait time.Duration) *Gateway {
	return New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0, 0), WithUpstreamInflight(perHost, perTenant, wait))
}

func coldArt(name string) registry.Artifact {
	return registry.Artifact{Ecosystem: "npm", Name: name, Version: "1.0.0", Path: name + ".tgz"}
}

// fetchInBackground fetches art and reports the outcome on the returned
// channel once the body has been read and closed.
func fetchInBackground(gw *Gateway, p auth.Principal, art registry.Artifact, adapter registry.Adapter) <-chan error {
	done := make(chan error, 1)
	go func() {
		rc, _, err := gw.FetchWithAdapter(context.Background(), p, art, adapter)
		if err == nil {
			_, _ = io.Copy(io.Discard, rc)
			err = rc.Close()
		}
		done <- err
	}()
	return done
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func requireBusy(t *testing.T, err error, retryAfter time.Duration) {
	t.Helper()
	var busy *ErrUpstreamBusy
	if !errors.As(err, &busy) {
		t.Fatalf("err = %v, want ErrUpstreamBusy", err)
	}
	requireRetryAfter(t, busy.RetryAfter, retryAfter)
}

// requireRetryAfter fails t unless got is a jittered Retry-After of want: from
// want to one and a half times it, in whole seconds.
func requireRetryAfter(t *testing.T, got, want time.Duration) {
	t.Helper()
	if got < ceilSecond(want) || got > ceilSecond(want+want/2) || got%time.Second != 0 {
		t.Fatalf("RetryAfter = %s, want %s to %s", got, ceilSecond(want), ceilSecond(want+want/2))
	}
}

func requireNoSlots(t *testing.T, gw *Gateway, keys ...string) {
	t.Helper()
	for _, k := range keys {
		waitUntil(t, k+" holds no slot", func() bool { return gw.inflightCaps.slots.InUse(k) == 0 })
	}
}

// A tenant's open bodies count against its cap, and a fetch past it waits out
// the queue and is refused with Retry-After, without reaching the upstream.
// Another tenant is not held up.
func TestUpstreamInflight_CapsEachTenant(t *testing.T) {
	gw := inflightGateway(0, 2, 30*time.Millisecond)
	adapter := newHeldAdapter()
	a := auth.Principal{TenantID: "a"}

	first := fetchInBackground(gw, a, coldArt("a1"), adapter)
	second := fetchInBackground(gw, a, coldArt("a2"), adapter)
	waitUntil(t, "both bodies are open", func() bool { return adapter.fetches.Load() == 2 })

	start := time.Now()
	_, _, err := gw.FetchWithAdapter(context.Background(), a, coldArt("a3"), adapter)
	requireBusy(t, err, time.Second)
	if waited := time.Since(start); waited < 30*time.Millisecond {
		t.Fatalf("refused after %s, before the queue wait ran out", waited)
	}
	if n := adapter.fetches.Load(); n != 2 {
		t.Fatalf("upstream fetches = %d, want 2: a refused fetch must not reach it", n)
	}

	other := fetchInBackground(gw, auth.Principal{TenantID: "b"}, coldArt("b1"), adapter)
	waitUntil(t, "the other tenant's body is open", func() bool { return adapter.fetches.Load() == 3 })

	close(adapter.release)
	for _, done := range []<-chan error{first, second, other} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, "tenant:a:npm", "tenant:b:npm")
}

// The host's cap bounds all tenants together.
func TestUpstreamInflight_CapsEachHost(t *testing.T) {
	gw := inflightGateway(2, 0, 0)
	adapter := newHeldAdapter()
	first := fetchInBackground(gw, auth.Principal{TenantID: "a"}, coldArt("a1"), adapter)
	second := fetchInBackground(gw, auth.Principal{TenantID: "b"}, coldArt("b1"), adapter)
	waitUntil(t, "both bodies are open", func() bool { return adapter.fetches.Load() == 2 })

	_, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "c"}, coldArt("c1"), adapter)
	requireBusy(t, err, time.Second)

	close(adapter.release)
	for _, done := range []<-chan error{first, second} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, "host:npm")
}

// A queued fetch goes out as soon as a slot frees within the wait.
func TestUpstreamInflight_QueuedFetchTakesAFreedSlot(t *testing.T) {
	gw := inflightGateway(0, 1, 5*time.Second)
	adapter := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	first := fetchInBackground(gw, p, coldArt("a1"), adapter)
	waitUntil(t, "the first body is open", func() bool { return adapter.fetches.Load() == 1 })
	queued := fetchInBackground(gw, p, coldArt("a2"), adapter)

	time.Sleep(20 * time.Millisecond)
	close(adapter.release)
	for _, done := range []<-chan error{first, queued} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := adapter.fetches.Load(); n != 2 {
		t.Fatalf("upstream fetches = %d, want 2", n)
	}
}

// A request that gives up while queued gets its own context's error, not a
// refusal, and leaves the queue.
func TestUpstreamInflight_CancelledWaiterLeavesTheQueue(t *testing.T) {
	gw := inflightGateway(0, 1, 5*time.Second)
	adapter := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	call := UpstreamCall{Principal: p, Artifact: coldArt("a1"), Adapter: adapter, Anonymous: true}

	held, err := gw.fetchUpstream(context.Background(), p, coldArt("a1"), adapter)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() {
		_, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (struct{}, error) {
			return struct{}{}, nil
		})
		got <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	err = <-got
	var busy *ErrUpstreamBusy
	if !errors.Is(err, context.Canceled) || errors.As(err, &busy) {
		t.Fatalf("err = %v, want the request's own cancellation", err)
	}

	_ = held.Close()
	requireNoSlots(t, gw, "tenant:a:npm")
	if _, err := CallUpstream(context.Background(), gw, call, func(context.Context, *registry.Credential) (struct{}, error) {
		return struct{}{}, nil
	}); err != nil {
		t.Fatalf("a call after the cancelled waiter: %v", err)
	}
}

// The slot is held for as long as the body is open, and given back exactly
// once whether the body is read to its end without being closed, closed
// without being read, or both.
func TestUpstreamInflight_BodyHoldsTheSlot(t *testing.T) {
	cases := map[string]func(t *testing.T, rc io.ReadCloser){
		"read to EOF, never closed": func(t *testing.T, rc io.ReadCloser) {
			if _, err := io.ReadAll(rc); err != nil {
				t.Fatal(err)
			}
		},
		"closed unread": func(t *testing.T, rc io.ReadCloser) {
			_ = rc.Close()
		},
		"read, then closed twice": func(t *testing.T, rc io.ReadCloser) {
			_, _ = io.ReadAll(rc)
			_ = rc.Close()
			_ = rc.Close()
		},
	}
	for name, finish := range cases {
		t.Run(name, func(t *testing.T) {
			gw := inflightGateway(1, 1, 0)
			adapter := newHeldAdapter()
			close(adapter.release)
			p := auth.Principal{TenantID: "a"}

			rc, err := gw.fetchUpstream(context.Background(), p, coldArt("x"), adapter)
			if err != nil {
				t.Fatal(err)
			}
			if n := gw.inflightCaps.slots.InUse("tenant:a:npm"); n != 1 {
				t.Fatalf("slots held while the body is open = %d, want 1", n)
			}
			if _, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), adapter); err == nil {
				t.Fatal("a second body opened past a cap of one")
			}
			finish(t, rc)
			for _, k := range []string{"tenant:a:npm", "host:npm"} {
				if n := gw.inflightCaps.slots.InUse(k); n != 0 {
					t.Fatalf("%s slots held after the body ended = %d, want 0", k, n)
				}
			}
			// Given back once: a second holder still fits, and only one.
			rc2, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), adapter)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rc2.Close() }()
			if n := gw.inflightCaps.slots.InUse("tenant:a:npm"); n != 1 {
				t.Fatalf("slots held = %d, want 1", n)
			}
		})
	}
}

// A direct-mode download holds its slot until the client's stream ends.
func TestUpstreamInflight_DirectModeHoldsUntilTheStreamEnds(t *testing.T) {
	gw := inflightGateway(0, 1, 0)
	adapter := newHeldAdapter()
	close(adapter.release)
	p := auth.Principal{TenantID: "a"}

	rc, _, err := gw.fetchMode(context.Background(), p, coldArt("x"), adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	if n := gw.inflightCaps.slots.InUse("tenant:a:npm"); n != 1 {
		t.Fatalf("slots held while streaming = %d, want 1", n)
	}
	if _, _, err := gw.fetchMode(context.Background(), p, coldArt("y"), adapter, FetchModeDirect); err == nil {
		t.Fatal("a second direct download opened past a cap of one")
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	requireNoSlots(t, gw, "tenant:a:npm")
}

// Long artifact bodies holding every artifact slot leave metadata reads their
// own.
func TestUpstreamInflight_MetadataIsNotStarvedByArtifactBodies(t *testing.T) {
	gw := inflightGateway(1, 1, 0)
	adapter := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	held := fetchInBackground(gw, p, coldArt("big-layer"), adapter)
	waitUntil(t, "the artifact body is open", func() bool { return adapter.fetches.Load() == 1 })

	res, err := gw.FetchMetadataLiveStale(context.Background(), p, registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, adapter)
	if err != nil {
		t.Fatalf("metadata read beside a held artifact slot: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if n := gw.inflightCaps.slots.InUse("meta:tenant:a:npm"); n != 0 {
		t.Fatalf("metadata slots held after the read returned = %d, want 0", n)
	}
	close(adapter.release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
}

// Callers coalesced onto one cold fetch share its slot.
func TestUpstreamInflight_CoalescedFetchTakesOneSlot(t *testing.T) {
	gw := inflightGateway(0, 1, 0)
	adapter := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	var dones []<-chan error
	for range 8 {
		dones = append(dones, fetchInBackground(gw, p, coldArt("popular"), adapter))
	}
	waitUntil(t, "the fetch is open", func() bool { return adapter.fetches.Load() == 1 })
	time.Sleep(20 * time.Millisecond) // let the followers join
	close(adapter.release)
	for _, done := range dones {
		if err := <-done; err != nil {
			t.Fatalf("a coalesced caller was refused: %v", err)
		}
	}
	if n := adapter.fetches.Load(); n != 1 {
		t.Fatalf("upstream fetches = %d, want 1", n)
	}
}

// No slot is left behind when the fetch panics, the body's read panics, the
// rate limit refuses, or the credential cannot be resolved.
func TestUpstreamInflight_NoLeakOnPanicsAndErrors(t *testing.T) {
	p := auth.Principal{TenantID: "a"}
	fetchRecovering := func(gw *Gateway, art registry.Artifact, adapter registry.Adapter) (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = fmt.Errorf("panic: %v", v)
			}
		}()
		rc, _, err := gw.FetchWithAdapter(context.Background(), p, art, adapter)
		if err == nil {
			_ = rc.Close()
		}
		return err
	}

	t.Run("fetch panics", func(t *testing.T) {
		gw := inflightGateway(1, 1, 0)
		adapter := newHeldAdapter()
		adapter.panicFetch = true
		if err := fetchRecovering(gw, coldArt("x"), adapter); err == nil {
			t.Fatal("want the panic")
		}
		requireNoSlots(t, gw, "tenant:a:npm", "host:npm", upstreamTotalKey)
	})
	t.Run("body read panics", func(t *testing.T) {
		gw := inflightGateway(1, 1, 0)
		adapter := newHeldAdapter()
		adapter.panicRead = true
		close(adapter.release)
		if err := fetchRecovering(gw, coldArt("x"), adapter); err == nil {
			t.Fatal("want the panic")
		}
		requireNoSlots(t, gw, "tenant:a:npm", "host:npm", upstreamTotalKey)
	})
	t.Run("rate limit refuses", func(t *testing.T) {
		gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0.01, 1), WithUpstreamMaxWait(time.Millisecond), WithUpstreamInflight(1, 1, 0))
		adapter := &fakeAdapter{name: "npm", body: "x"}
		if err := fetchRecovering(gw, coldArt("x"), adapter); err != nil {
			t.Fatal(err)
		}
		err := fetchRecovering(gw, coldArt("y"), adapter)
		var busy *ErrUpstreamBusy
		if !errors.As(err, &busy) {
			t.Fatalf("err = %v, want the rate limit's refusal", err)
		}
		requireNoSlots(t, gw, "tenant:a:npm", "host:npm", upstreamTotalKey)
	})
	t.Run("credential unavailable", func(t *testing.T) {
		gw := inflightGateway(1, 1, 0)
		adapter := &credentialedFake{fakeAdapter: fakeAdapter{name: "npm", body: "x"}}
		art := coldArt("x")
		art.UpstreamCredentialID = "cred-1"
		if err := fetchRecovering(gw, art, adapter); !errors.Is(err, ErrCredentialUnavailable) {
			t.Fatalf("err = %v, want ErrCredentialUnavailable", err)
		}
		requireNoSlots(t, gw, "tenant:a:npm", "host:npm", upstreamTotalKey)
	})
}

type credentialedFake struct{ fakeAdapter }

func (c *credentialedFake) FetchWithCredential(ctx context.Context, art registry.Artifact, _ registry.Credential) (io.ReadCloser, error) {
	return c.Fetch(ctx, art)
}

// Never more bodies open than the cap under many concurrent cold fetches, and
// none held once they are done.
func TestUpstreamInflight_ConcurrentFetchesStayUnderTheCap(t *testing.T) {
	const tenantCap = 4
	gw := inflightGateway(0, tenantCap, 5*time.Second)
	WithUpstreamQueue(0)(gw) // every fetch queues, however many
	adapter := &slowBodyAdapter{}
	p := auth.Principal{TenantID: "a"}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			art := registry.Artifact{Ecosystem: "npm", Name: fmt.Sprintf("c-%d", i), Version: "1.0.0", Path: fmt.Sprintf("c-%d.tgz", i)}
			rc, _, err := gw.FetchWithAdapter(context.Background(), p, art, adapter)
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, rc)
			_ = rc.Close()
		})
	}
	wg.Wait()
	if peak := adapter.bodies.Peak(); peak > tenantCap {
		t.Fatalf("peak open bodies = %d, want at most %d", peak, tenantCap)
	}
	requireNoSlots(t, gw, "tenant:a:npm")
}
