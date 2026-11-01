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

func inflightGateway(perHost int, wait time.Duration, opts ...Option) *Gateway {
	opts = append([]Option{WithUpstreamRateLimit(0, 0), WithUpstreamInflight(perHost, wait)}, opts...)
	return New(storagetest.Shared{Store: memstore.New()}, opts...)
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

// requireBusy fails t unless err is ErrUpstreamBusy with the base Retry-After
// want, not yet spread for the clients refused together.
func requireBusy(t *testing.T, err error, want time.Duration) {
	t.Helper()
	var busy *ErrUpstreamBusy
	if !errors.As(err, &busy) {
		t.Fatalf("err = %v, want ErrUpstreamBusy", err)
	}
	if busy.RetryAfter != want {
		t.Fatalf("RetryAfter = %s, want the base %s", busy.RetryAfter, want)
	}
}

// requireNoSlots fails t unless gw's slots all come back: every dispatcher
// idle and, with fair queuing off, none of keys held.
func requireNoSlots(t *testing.T, gw *Gateway, keys ...string) {
	t.Helper()
	c := gw.inflightCaps
	waitUntil(t, "every slot is given back", func() bool {
		if c.fair {
			a, m := c.artifact.Stats(), c.metadata.Stats()
			if a.Executing+a.Waiting+m.Executing+m.Waiting != 0 || c.lane.Waiting() != 0 {
				return false
			}
		}
		for _, k := range keys {
			if c.slots.InUse(k) != 0 {
				return false
			}
		}
		return true
	})
}

// executing is how many artifact slots gw has handed out.
func executing(gw *Gateway) int64 { return gw.inflightCaps.artifact.Stats().Executing }

// With two tenants in the deployment, a tenant's open bodies stop at half the
// host's cap, and a fetch past that waits out the queue and is refused with
// the queue wait as its Retry-After, without reaching the upstream. Another
// tenant is not held up.
func TestUpstreamInflight_CeilingCapsEachTenant(t *testing.T) {
	gw := inflightGateway(4, 30*time.Millisecond)
	gw.SetUpstreamTenantCount(2)
	adapter := newHeldAdapter()
	a := auth.Principal{TenantID: "a"}

	first := fetchInBackground(gw, a, coldArt("a1"), adapter)
	second := fetchInBackground(gw, a, coldArt("a2"), adapter)
	waitUntil(t, "both bodies are open", func() bool { return adapter.fetches.Load() == 2 })

	start := time.Now()
	_, _, err := gw.FetchWithAdapter(context.Background(), a, coldArt("a3"), adapter)
	requireBusy(t, err, 30*time.Millisecond)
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
	requireNoSlots(t, gw)
}

// Alone in the deployment, a tenant may use the whole host; once the count
// says there are two, it is held to half again.
func TestUpstreamInflight_TenantCountTurnsTheCeilingOnAndOff(t *testing.T) {
	gw := inflightGateway(4, 0)
	adapter := newHeldAdapter()
	close(adapter.release)
	a := auth.Principal{TenantID: "a"}
	gw.SetUpstreamTenantCount(1)
	var bodies []io.ReadCloser
	for i := range 4 {
		rc, err := gw.fetchUpstream(context.Background(), a, coldArt(fmt.Sprintf("x%d", i)), adapter, nil)
		if err != nil {
			t.Fatalf("alone, fetch %d: %v", i, err)
		}
		bodies = append(bodies, rc)
	}
	for _, rc := range bodies {
		_ = rc.Close()
	}

	gw.SetUpstreamTenantCount(2)
	bodies = bodies[:0]
	for i := range 2 {
		rc, err := gw.fetchUpstream(context.Background(), a, coldArt(fmt.Sprintf("y%d", i)), adapter, nil)
		if err != nil {
			t.Fatalf("beside another tenant, fetch %d: %v", i, err)
		}
		bodies = append(bodies, rc)
	}
	if _, err := gw.fetchUpstream(context.Background(), a, coldArt("y2"), adapter, nil); !isBusy(err) {
		t.Fatalf("past half beside another tenant: err = %v, want ErrUpstreamBusy", err)
	}
	for _, rc := range bodies {
		_ = rc.Close()
	}
	requireNoSlots(t, gw)
}

// The host's cap bounds all tenants together.
func TestUpstreamInflight_CapsEachHost(t *testing.T) {
	gw := inflightGateway(2, 0)
	adapter := newHeldAdapter()
	first := fetchInBackground(gw, auth.Principal{TenantID: "a"}, coldArt("a1"), adapter)
	second := fetchInBackground(gw, auth.Principal{TenantID: "b"}, coldArt("b1"), adapter)
	waitUntil(t, "both bodies are open", func() bool { return adapter.fetches.Load() == 2 })

	_, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "c"}, coldArt("c1"), adapter)
	if !isBusy(err) {
		t.Fatalf("err = %v, want ErrUpstreamBusy", err)
	}

	close(adapter.release)
	for _, done := range []<-chan error{first, second} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw)
}

// A queued fetch goes out as soon as a slot frees within the wait.
func TestUpstreamInflight_QueuedFetchTakesAFreedSlot(t *testing.T) {
	gw := inflightGateway(1, 5*time.Second)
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
	gw := inflightGateway(1, 5*time.Second)
	adapter := newHeldAdapter()
	p := auth.Principal{TenantID: "a"}
	call := UpstreamCall{Principal: p, Artifact: coldArt("a1"), Adapter: adapter, Anonymous: true}

	held, err := gw.fetchUpstream(context.Background(), p, coldArt("a1"), adapter, nil)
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
	requireNoSlots(t, gw)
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
			gw := inflightGateway(1, 0)
			adapter := newHeldAdapter()
			close(adapter.release)
			p := auth.Principal{TenantID: "a"}

			rc, err := gw.fetchUpstream(context.Background(), p, coldArt("x"), adapter, nil)
			if err != nil {
				t.Fatal(err)
			}
			if n := executing(gw); n != 1 {
				t.Fatalf("slots held while the body is open = %d, want 1", n)
			}
			if _, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), adapter, nil); err == nil {
				t.Fatal("a second body opened past a cap of one")
			}
			finish(t, rc)
			if n := executing(gw); n != 0 {
				t.Fatalf("slots held after the body ended = %d, want 0", n)
			}
			// Given back once: a second holder still fits, and only one.
			rc2, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), adapter, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rc2.Close() }()
			if n := executing(gw); n != 1 {
				t.Fatalf("slots held = %d, want 1", n)
			}
		})
	}
}

// A direct-mode download holds its slot until the client's stream ends.
func TestUpstreamInflight_DirectModeHoldsUntilTheStreamEnds(t *testing.T) {
	gw := inflightGateway(1, 0)
	adapter := newHeldAdapter()
	close(adapter.release)
	p := auth.Principal{TenantID: "a"}

	rc, _, err := gw.fetchMode(context.Background(), p, coldArt("x"), adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	if n := executing(gw); n != 1 {
		t.Fatalf("slots held while streaming = %d, want 1", n)
	}
	if _, _, err := gw.fetchMode(context.Background(), p, coldArt("y"), adapter, FetchModeDirect); err == nil {
		t.Fatal("a second direct download opened past a cap of one")
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	requireNoSlots(t, gw)
}

// Long artifact bodies holding every artifact slot leave metadata reads their
// own, which go through the metadata dispatcher.
func TestUpstreamInflight_MetadataIsNotStarvedByArtifactBodies(t *testing.T) {
	gw := inflightGateway(1, 0)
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
	if n := gw.inflightCaps.metadata.Stats().Executing; n != 0 {
		t.Fatalf("metadata slots held after the read returned = %d, want 0", n)
	}
	close(adapter.release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
}

// Callers coalesced onto one cold fetch share its slot.
func TestUpstreamInflight_CoalescedFetchTakesOneSlot(t *testing.T) {
	gw := inflightGateway(1, 0)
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
		gw := inflightGateway(1, 0)
		adapter := newHeldAdapter()
		adapter.panicFetch = true
		if err := fetchRecovering(gw, coldArt("x"), adapter); err == nil {
			t.Fatal("want the panic")
		}
		requireNoSlots(t, gw)
	})
	t.Run("body read panics", func(t *testing.T) {
		gw := inflightGateway(1, 0)
		adapter := newHeldAdapter()
		adapter.panicRead = true
		close(adapter.release)
		if err := fetchRecovering(gw, coldArt("x"), adapter); err == nil {
			t.Fatal("want the panic")
		}
		requireNoSlots(t, gw)
	})
	t.Run("rate limit refuses", func(t *testing.T) {
		gw := New(storagetest.Shared{Store: memstore.New()}, WithUpstreamRateLimit(0.01, 1), WithUpstreamMaxWait(time.Millisecond), WithUpstreamInflight(1, 0))
		adapter := &fakeAdapter{name: "npm", body: "x"}
		if err := fetchRecovering(gw, coldArt("x"), adapter); err != nil {
			t.Fatal(err)
		}
		err := fetchRecovering(gw, coldArt("y"), adapter)
		var busy *ErrUpstreamBusy
		if !errors.As(err, &busy) {
			t.Fatalf("err = %v, want the rate limit's refusal", err)
		}
		requireNoSlots(t, gw)
	})
	t.Run("credential unavailable", func(t *testing.T) {
		gw := inflightGateway(1, 0)
		adapter := &credentialedFake{fakeAdapter: fakeAdapter{name: "npm", body: "x"}}
		art := coldArt("x")
		art.UpstreamCredentialID = "cred-1"
		if err := fetchRecovering(gw, art, adapter); !errors.Is(err, ErrCredentialUnavailable) {
			t.Fatalf("err = %v, want ErrCredentialUnavailable", err)
		}
		requireNoSlots(t, gw)
	})
}

type credentialedFake struct{ fakeAdapter }

func (c *credentialedFake) FetchWithCredential(ctx context.Context, art registry.Artifact, _ registry.Credential) (io.ReadCloser, error) {
	return c.Fetch(ctx, art)
}

// Never more bodies open than the cap under concurrent cold fetches that
// fill the tenant's wait line, and none held once they are done.
func TestUpstreamInflight_ConcurrentFetchesStayUnderTheCap(t *testing.T) {
	const hostCap = 4
	gw := inflightGateway(hostCap, 5*time.Second)
	adapter := &slowBodyAdapter{}
	p := auth.Principal{TenantID: "a"}
	var wg sync.WaitGroup
	for i := range 3 * hostCap { // the cap, and the twice it its line holds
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
	if peak := adapter.bodies.Peak(); peak > hostCap {
		t.Fatalf("peak open bodies = %d, want at most %d", peak, hostCap)
	}
	requireNoSlots(t, gw)
}

// Every spelling of one upstream host is one key: the slots, the rate
// buckets, the backoff window and the quota.
func TestUpstreamInflight_CanonicalHostKeys(t *testing.T) {
	gw := inflightGateway(1, 0)
	held := newHeldAdapter()
	spellings := []string{"registry-1.docker.io", "Registry-1.Docker.IO:443", "index.docker.io.", "docker.io"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:00", RegistryID: "r1"}
	first := hostHeldAdapter{held, spellings[0]}
	rc, err := gw.fetchUpstream(context.Background(), auth.Principal{TenantID: "a"}, art, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range spellings[1:] {
		other := hostHeldAdapter{held, s}
		if _, err := gw.fetchUpstream(context.Background(), auth.Principal{TenantID: "b"}, art, other, nil); !isBusy(err) {
			t.Errorf("%s beside %s's held slot: err = %v, want the shared cap's refusal", s, spellings[0], err)
		}
		if a, b := gw.upstreamRateKey(art, first), gw.upstreamRateKey(art, other); a != b || a != "docker.io" {
			t.Errorf("rate keys %q and %q, want both docker.io", a, b)
		}
		if a, b := gw.quotaKeyFor(auth.Principal{}, art, first), gw.quotaKeyFor(auth.Principal{}, art, other); a != b {
			t.Errorf("quota keys %q and %q differ", a, b)
		}
	}
	_ = rc.Close()

	gw.observeUpstream("a", art, first, throttled429(art))
	if err := gw.checkBackoff(art, hostHeldAdapter{held, spellings[1]}); err == nil {
		t.Error("another spelling is not inside the backoff window")
	}
}

// KURRA_UPSTREAM_HOST_LIMITS' max_inflight caps its host in each budget, by
// any spelling, and leaves other hosts the default.
func TestUpstreamInflight_HostLimits(t *testing.T) {
	gw := inflightGateway(4, 0, WithUpstreamHostLimits(map[string]UpstreamHostLimit{"GHCR.io": {MaxInflight: 1}}))
	held := newHeldAdapter()
	close(held.release)
	p := auth.Principal{TenantID: "a"}
	ghcr, other := hostHeldAdapter{held, "ghcr.io:443"}, hostHeldAdapter{held, "quay.io"}
	rc, err := gw.fetchUpstream(context.Background(), p, coldArt("x"), ghcr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := gw.fetchUpstream(context.Background(), p, coldArt("y"), ghcr, nil); !isBusy(err) {
		t.Fatalf("past ghcr.io's cap of one: err = %v, want ErrUpstreamBusy", err)
	}
	for i := range 4 {
		rc, err := gw.fetchUpstream(context.Background(), p, coldArt(fmt.Sprintf("q%d", i)), other, nil)
		if err != nil {
			t.Fatalf("quay.io under the default cap, fetch %d: %v", i, err)
		}
		defer func() { _ = rc.Close() }()
	}
	if got := gw.inflightCaps.metadata.ConfiguredCap("ghcr.io"); got != 1 {
		t.Fatalf("metadata cap of ghcr.io = %d, want 1", got)
	}
}

// A host's rps and burst replace the shared ceiling toward it.
func TestUpstreamInflight_HostLimitsRateCeiling(t *testing.T) {
	gw, adapter := upstreamCallGateway(t, WithUpstreamHostLimits(map[string]UpstreamHostLimit{"registry.example": {RPS: 0.001, Burst: 1}}), WithUpstreamMaxWait(time.Millisecond))
	call := upstreamCallFor(gw, adapter, false)
	noop := func(context.Context, *registry.Credential) (int, error) { return 0, nil }
	if _, err := CallUpstream(context.Background(), gw, call, noop); err != nil {
		t.Fatal(err)
	}
	other := call
	other.Principal.TenantID = "t2"
	if _, err := CallUpstream(context.Background(), gw, other, noop); !isBusy(err) {
		t.Fatalf("another tenant past the host's ceiling of one: err = %v, want ErrUpstreamBusy", err)
	}
}

// Off, the caps are first-come lines: a host's slots and the replica's, with
// no tenant ceiling, no pause in the queue and no tenant count.
func TestUpstreamInflight_FairQueuingOff(t *testing.T) {
	gw := inflightGateway(2, 5*time.Second, WithUpstreamFairQueuing(false))
	if gw.UpstreamFairQueuing() || gw.inflightCaps.artifact != nil {
		t.Fatal("fair queuing is still on")
	}
	gw.SetUpstreamTenantCount(2)
	held := newHeldAdapter()
	a := auth.Principal{TenantID: "a"}
	first := fetchInBackground(gw, a, coldArt("a1"), held)
	second := fetchInBackground(gw, a, coldArt("a2"), held)
	waitUntil(t, "one tenant holds the whole host", func() bool { return gw.inflightCaps.slots.InUse("host:npm") == 2 })

	queued := fetchInBackground(gw, auth.Principal{TenantID: "b"}, coldArt("b1"), held)
	waitUntil(t, "the next call queues", func() bool { return gw.inflightCaps.slots.Waiting() == 1 })
	// A throttling answer does not empty the queue: only the window before
	// the slot refuses.
	gw.observeHost(context.Background(), artifactCall(a, coldArt("a1"), held), throttled429(coldArt("a1")))
	time.Sleep(20 * time.Millisecond)
	if gw.inflightCaps.slots.Waiting() != 1 {
		t.Fatal("the queued call left the queue")
	}
	close(held.release)
	for _, done := range []<-chan error{first, second, queued} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	requireNoSlots(t, gw, "host:npm", upstreamTotalKey)
}

// A metadata check made while serving a hit takes the host's lane: it never
// waits behind misses filling the metadata dispatcher, and the lane and the
// dispatcher together never pass the host's cap.
func TestUpstreamInflight_HitLane(t *testing.T) {
	const hostCap = 16 // a lane of 2, and 14 for the dispatcher
	gw := inflightGateway(hostCap, time.Minute)
	adapter := newHeldAdapter()
	call := UpstreamCall{Principal: auth.Principal{TenantID: "a"}, Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, Adapter: adapter, Kind: UpstreamMetadata}
	release := make(chan struct{})
	var open, peak atomic.Int32
	hold := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (int, error) {
				n := open.Add(1)
				for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
				}
				<-release
				open.Add(-1)
				return 0, nil
			})
			done <- err
		}()
		return done
	}
	var dones []<-chan error
	for range hostCap + 2 { // every dispatcher slot, and two misses queued
		dones = append(dones, hold(context.Background()))
	}
	waitUntil(t, "the dispatcher is full", func() bool { return open.Load() == hostCap-2 })
	waitUntil(t, "misses queue", func() bool { return gw.inflightCaps.metadata.Stats().Waiting == 4 })

	hits := []<-chan error{hold(withHitLane(context.Background())), hold(withHitLane(context.Background()))}
	waitUntil(t, "both hits run beside the queued misses", func() bool { return open.Load() == hostCap })
	queuedHit := hold(withHitLane(context.Background()))
	time.Sleep(20 * time.Millisecond)
	if n := open.Load(); n != hostCap {
		t.Fatalf("open calls = %d, want the host's cap of %d: a third hit must wait for the lane", n, hostCap)
	}
	close(release)
	for _, done := range append(append(dones, hits...), queuedHit) {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if p := peak.Load(); p > hostCap {
		t.Fatalf("peak open calls = %d, past the host's cap of %d", p, hostCap)
	}
	requireNoSlots(t, gw)
}

// A hit's check whose lane is full, or whose tokens are not there now, is
// refused at once for its gate to answer with its own posture.
func TestUpstreamInflight_HitLaneNeverWaitsForTokensOrALongLine(t *testing.T) {
	refusal := func(err error) string {
		var hl *errHitLane
		if errors.As(err, &hl) {
			return hl.reason
		}
		return ""
	}
	noop := func(context.Context, *registry.Credential) (int, error) { return 0, nil }
	t.Run("tokens", func(t *testing.T) {
		gw, adapter := upstreamCallGateway(t, WithUpstreamRateLimit(0.001, 1))
		call := upstreamCallFor(gw, adapter, false)
		call.Kind = UpstreamMetadata
		ctx := withHitLane(context.Background())
		if _, err := CallUpstream(ctx, gw, call, noop); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err := CallUpstream(ctx, gw, call, noop)
		if refusal(err) != hitLaneTokens || time.Since(start) > 20*time.Millisecond {
			t.Fatalf("err = %v after %s, want %s at once", err, time.Since(start), hitLaneTokens)
		}
	})
	t.Run("full", func(t *testing.T) {
		gw := inflightGateway(8, time.Minute) // a lane of one, with a line of four
		adapter := newHeldAdapter()
		call := UpstreamCall{Principal: auth.Principal{TenantID: "a"}, Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, Adapter: adapter, Kind: UpstreamMetadata}
		ctx := withHitLane(context.Background())
		release := make(chan struct{})
		var dones []chan error
		for range 1 + hitLaneQueuePerSlot {
			done := make(chan error, 1)
			dones = append(dones, done)
			go func() {
				_, err := CallUpstream(ctx, gw, call, func(context.Context, *registry.Credential) (int, error) {
					<-release
					return 0, nil
				})
				done <- err
			}()
		}
		waitUntil(t, "the lane's line is full", func() bool { return gw.inflightCaps.lane.Waiting() == hitLaneQueuePerSlot })
		start := time.Now()
		_, err := CallUpstream(ctx, gw, call, noop)
		if refusal(err) != hitLaneFull || time.Since(start) > 20*time.Millisecond {
			t.Fatalf("err = %v after %s, want %s at once", err, time.Since(start), hitLaneFull)
		}
		close(release)
		for _, done := range dones {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The hit flag is set while a found object's controls run, and cleared for a
// fill.
func TestUpstreamInflight_HitLaneFlag(t *testing.T) {
	ctx := withHitLane(context.Background())
	if !onHitLane(ctx) || onHitLane(withoutHitLane(ctx)) || onHitLane(context.Background()) {
		t.Fatal("the flag does not follow withHitLane and withoutHitLane")
	}
	gw := inflightGateway(1, 0)
	age := &hitRecordingAge{}
	gw.Age = age
	if err := gw.clearHit(context.Background(), auth.Principal{TenantID: "a"}, coldArt("x"), "a/x", &fakeAdapter{name: "npm"}); err != nil {
		t.Fatal(err)
	}
	if !age.onHit.Load() {
		t.Fatal("clearHit ran the age gate off the hit lane")
	}
}

// hitRecordingAge is an age checker that records whether it ran on the hit
// lane and allows everything.
type hitRecordingAge struct{ onHit atomic.Bool }

func (a *hitRecordingAge) CheckAge(ctx context.Context, _ auth.Principal, _ registry.Artifact, _ ReleaseTimer) (AgeVerdict, error) {
	a.onHit.Store(onHitLane(ctx))
	return AgeVerdict{}, nil
}

// A fill's waiters follow its subscribers, under the session's lock.
func TestFillSession_WaitersFollowSubscribers(t *testing.T) {
	s := newFillSession()
	if n := s.waitersCount().Load(); n != 1 {
		t.Fatalf("a new session's waiters = %d, want its starter", n)
	}
	s.subscribe()
	s.subscribe()
	if n := s.waiters.Load(); n != 3 {
		t.Fatalf("waiters = %d, want 3", n)
	}
	s.unsubscribe()
	if n := s.waiters.Load(); n != 2 {
		t.Fatalf("after one left, waiters = %d, want 2", n)
	}
	s.mu.Lock()
	s.ended = true
	s.mu.Unlock()
	s.result()
	s.result()
	if n := s.waiters.Load(); n != 0 {
		t.Fatalf("after both had the result, waiters = %d, want 0", n)
	}
	if (*fillSession)(nil).waitersCount() != nil {
		t.Fatal("no session has waiters")
	}
}
