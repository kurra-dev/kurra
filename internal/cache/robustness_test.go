package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// gatedAttestation holds the build-attestation check until release is closed,
// signalling entered once the first check has started, and then refuses the
// file. The file is staged but not yet promoted while the check waits.
type gatedAttestation struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGatedAttestation() *gatedAttestation {
	return &gatedAttestation{entered: make(chan struct{}), release: make(chan struct{})}
}

func (a *gatedAttestation) CheckAttestation(context.Context, auth.Principal, registry.Artifact, AttestationLookup) (SignatureVerdict, error) {
	a.once.Do(func() { close(a.entered) })
	<-a.release
	return SignatureVerdict{Blocked: true, Reason: "the build provenance does not verify"}, nil
}

// waitEntered fails the test if the check is never reached.
func (a *gatedAttestation) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-a.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the attestation check was never reached")
	}
}

// failingDeleteStore is a store whose Delete always fails.
type failingDeleteStore struct{ storage.Store }

func (failingDeleteStore) Delete(context.Context, string) error {
	return errors.New("delete unavailable")
}

func robustnessGateway(t testing.TB, store storage.Store, adapter registry.Adapter) *Gateway {
	t.Helper()
	reg := registry.NewManager()
	reg.Register(adapter)
	return New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
}

// attestedGateway is robustnessGateway over an adapter that publishes a build
// attestation in the given state, with attestation records kept. Setting
// Gateway.Attestation then makes the post-stage attestation check the trigger
// for a refusal.
func attestedGateway(t testing.TB, store storage.Store, state registry.VerificationState) (*Gateway, *attestingAdapter) {
	t.Helper()
	adapter := &attestingAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: "tarball-bytes"}, has: true, state: state}
	gw := robustnessGateway(t, store, adapter)
	gw.Signatures = signature.New(nil)
	return gw, adapter
}

var (
	robustnessPrincipal = auth.Principal{TenantID: "t1"}
	robustnessArtifact  = registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0", Path: "left-pad-1.0.0.tgz"}
)

type fetchResult struct {
	body []byte
	err  error
}

func fetchAsync(gw *Gateway, adapter registry.Adapter, ctx context.Context) <-chan fetchResult {
	out := make(chan fetchResult, 1)
	go func() {
		rc, _, err := gw.FetchWithAdapter(ctx, robustnessPrincipal, robustnessArtifact, adapter)
		if err != nil {
			out <- fetchResult{err: err}
			return
		}
		defer func() { _ = rc.Close() }()
		b, err := io.ReadAll(rc)
		out <- fetchResult{body: b, err: err}
	}()
	return out
}

// A request that arrives while a cold fetch is still being checked must not
// be handed the bytes the checks are about to refuse.
func TestPopulate_BytesAreNotServedBeforeTheChecksPass(t *testing.T) {
	store := memstore.New()
	gw, adapter := attestedGateway(t, store, registry.VerificationInvalid)
	gate := newGatedAttestation()
	gw.Attestation = gate

	first := fetchAsync(gw, adapter, context.Background())
	gate.waitEntered(t)

	second := fetchAsync(gw, adapter, context.Background())
	select {
	case r := <-second:
		if r.err == nil {
			t.Fatalf("served %q to a second request while the checks were still running", r.body)
		}
	case <-time.After(300 * time.Millisecond):
		// Still waiting on the first fetch's verdict: acceptable.
	}

	close(gate.release)
	if r := <-first; !errors.As(r.err, new(*ErrAttestationBlocked)) {
		t.Fatalf("first request: expected ErrAttestationBlocked, got body=%q err=%v", r.body, r.err)
	}
	if r := <-second; r.err == nil {
		t.Fatalf("second request was served %q after the checks refused it", r.body)
	}
}

// A refused file whose removal fails must still never be served.
func TestPopulate_RefusedFileIsNotServedWhenItsDeleteFails(t *testing.T) {
	store := memstore.New()
	gw, adapter := attestedGateway(t, failingDeleteStore{store}, registry.VerificationInvalid)
	gw.Attestation = &attEnforcing{}

	if _, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter); !errors.As(err, new(*ErrAttestationBlocked)) {
		t.Fatalf("first fetch: expected ErrAttestationBlocked, got %v", err)
	}
	rc, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if err == nil {
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		t.Fatalf("second fetch served the refused file: %q", b)
	}
}

// A check that errors must not leave an unchecked file to be served.
func TestPopulate_FileIsNotServedAfterTheCheckErrors(t *testing.T) {
	store := memstore.New()
	gw, adapter := attestedGateway(t, store, registry.VerificationVerified)
	gw.Attestation = &attEnforcing{err: errors.New("checker unavailable")}

	if _, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter); !errors.As(err, new(*ErrAttestationBlocked)) {
		t.Fatalf("first fetch: expected the check to fail closed with ErrAttestationBlocked, got %v", err)
	}
	rc, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if err == nil {
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		t.Fatalf("second fetch served an unchecked file: %q", b)
	}
	if store.Len() != 0 {
		t.Fatalf("a refused file left %d object(s) in storage", store.Len())
	}
}

// panicOnceAdapter panics on its first Fetch and serves normally afterwards.
type panicOnceAdapter struct {
	fakeAdapter
	mu       sync.Mutex
	panicked bool
}

func (a *panicOnceAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	a.mu.Lock()
	first := !a.panicked
	a.panicked = true
	a.mu.Unlock()
	if first {
		panic("adapter bug")
	}
	return io.NopCloser(bytes.NewBufferString(a.body)), nil
}

// A panic in one cold fetch must not wedge every later request for the key.
func TestSingleflight_APanicDoesNotWedgeTheKey(t *testing.T) {
	adapter := &panicOnceAdapter{fakeAdapter: fakeAdapter{name: "npm", body: "tarball"}}
	gw := robustnessGateway(t, memstore.New(), adapter)

	func() {
		defer func() { _ = recover() }()
		_, _, _ = gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	}()

	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if r.err != nil {
			t.Fatalf("fetch after the panic: %v", r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a later request for the same artifact is blocked behind the panicked fetch")
	}
}

// A request waiting on another request's fetch gives up when its own context
// does.
func TestSingleflight_AFollowerHonoursItsOwnContext(t *testing.T) {
	adapter := &blockingAdapter{name: "npm", body: "tarball", release: make(chan struct{})}
	defer close(adapter.release)
	gw := robustnessGateway(t, memstore.New(), adapter)

	_ = fetchAsync(gw, adapter, context.Background())
	for adapter.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	select {
	case r := <-fetchAsync(gw, adapter, ctx):
		if !errors.Is(r.err, context.DeadlineExceeded) {
			t.Fatalf("expected the follower's deadline error, got body=%q err=%v", r.body, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a follower with an expired context is still waiting on the leader")
	}
}

// stallingAdapter sends a few bytes and then nothing.
type stallingAdapter struct{ fakeAdapter }

func (a *stallingAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	go func() { _, _ = pw.Write([]byte("partial")) }()
	return pr, nil
}

// An upstream that stops sending must not hold the fetch, and the requests
// coalesced behind it, open for ever.
func TestPopulate_AStalledUpstreamIsGivenUpOn(t *testing.T) {
	store := memstore.New()
	adapter := &stallingAdapter{fakeAdapter{name: "npm"}}
	gw := robustnessGateway(t, store, adapter)
	WithUpstreamIdleTimeout(100 * time.Millisecond)(gw)

	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if !errors.Is(r.err, ErrUpstreamStalled) {
			t.Fatalf("expected ErrUpstreamStalled, got body=%q err=%v", r.body, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the fetch is still waiting on an upstream that stopped sending")
	}
	if store.Len() != 0 {
		t.Fatalf("a stalled download left %d object(s) behind", store.Len())
	}
}

// trickleAdapter sends one byte every interval, for ever.
type trickleAdapter struct {
	fakeAdapter
	interval time.Duration
}

func (a *trickleAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	go func() {
		for {
			if _, err := pw.Write([]byte{'x'}); err != nil {
				return
			}
			time.Sleep(a.interval)
		}
	}()
	return pr, nil
}

// A body that keeps sending a trickle never trips the idle timeout, so a floor
// on throughput ends it.
func TestPopulate_ATrickleBelowTheMinimumRateIsGivenUpOn(t *testing.T) {
	store := memstore.New()
	adapter := &trickleAdapter{fakeAdapter{name: "npm"}, 5 * time.Millisecond}
	gw := robustnessGateway(t, store, adapter)
	WithUpstreamIdleTimeout(time.Second)(gw)
	WithUpstreamMinRate(10_000, 50*time.Millisecond)(gw)

	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if !errors.Is(r.err, ErrUpstreamStalled) {
			t.Fatalf("expected ErrUpstreamStalled, got body=%q err=%v", r.body, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a trickling upstream is still holding the fetch")
	}
	if store.Len() != 0 {
		t.Fatalf("a slow download left %d object(s) behind", store.Len())
	}
}

// A body that is fast enough but never ends is cut off at the overall cap.
func TestPopulate_AFetchPastTheOverallCapIsGivenUpOn(t *testing.T) {
	adapter := &endlessAdapter{fakeAdapter{name: "npm"}}
	gw := robustnessGateway(t, memstore.New(), adapter)
	WithUpstreamMaxFetchTime(100 * time.Millisecond)(gw)

	select {
	case r := <-fetchAsync(gw, adapter, context.Background()):
		if !errors.Is(r.err, ErrUpstreamStalled) {
			t.Fatalf("expected ErrUpstreamStalled, got err=%v", r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an endless upstream body is still being read")
	}
}

type endlessAdapter struct{ fakeAdapter }

func (a *endlessAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(endlessReader{}), nil
}

type endlessReader struct{}

func (endlessReader) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return len(p), nil
}

// A healthy download is left alone by both limits.
func TestPopulate_AFastEnoughDownloadIsNotCut(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	WithUpstreamMinRate(1000, time.Hour)(gw)
	WithUpstreamMaxFetchTime(time.Minute)(gw)
	if r := <-fetchAsync(gw, adapter, context.Background()); r.err != nil {
		t.Fatalf("fetch: %v", r.err)
	}
}

// Expired verdicts must not accumulate in the cache.
func TestCachedBlocklist_ExpiredEntriesAreNotRetained(t *testing.T) {
	c := NewCachedBlocklistChecker(allowAll{})
	past := time.Now().Add(-time.Hour)
	for i := range 1000 {
		c.entries.Store(fmt.Sprint("old-", i), blocklistCacheEntry{expiresAt: past})
	}
	if _, err := c.Check(context.Background(), robustnessPrincipal, robustnessArtifact); err != nil {
		t.Fatal(err)
	}
	// The sweep runs off the request path.
	deadline := time.After(3 * time.Second)
	for c.size() > 10 {
		select {
		case <-deadline:
			t.Fatalf("%d expired entries are still held after a later check", c.size())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// A lookup that fails after its verdict expired keeps enforcing the last
// block it knew.
func TestCachedBlocklist_KeepsEnforcingTheLastBlockWhenTheLookupFails(t *testing.T) {
	inner := &flakyChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"manual block"}}}
	c := NewCachedBlocklistChecker(inner)
	if v, err := c.Check(context.Background(), robustnessPrincipal, robustnessArtifact); err != nil || v.Decision != policy.Block {
		t.Fatalf("priming check: %v %v", v, err)
	}
	key := blocklistCacheKey(robustnessPrincipal.TenantID, robustnessArtifact)
	c.entries.Update(key, func(e blocklistCacheEntry, _ bool) (blocklistCacheEntry, bool) {
		e.expiresAt = time.Now().Add(-time.Minute)
		return e, true
	})
	inner.fail = true

	v, err := c.Check(context.Background(), robustnessPrincipal, robustnessArtifact)
	if err == nil && v.Decision == policy.Block {
		return
	}
	t.Fatalf("expected the last Block verdict while the lookup is failing, got %v / %v", v, err)
}

type allowAll struct{}

func (allowAll) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{Decision: policy.Allow}, nil
}

type flakyChecker struct {
	verdict policy.Verdict
	fail    bool
}

func (f *flakyChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	if f.fail {
		return policy.Verdict{}, errors.New("database unavailable")
	}
	return f.verdict, nil
}
