package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

type fakeAgeChecker struct {
	verdict AgeVerdict
	err     error
}

func (f fakeAgeChecker) CheckAge(context.Context, auth.Principal, registry.Artifact, ReleaseTimer) (AgeVerdict, error) {
	return f.verdict, f.err
}

// releaseTimeAdapter is a fakeAdapter that also states release times.
type releaseTimeAdapter struct {
	*fakeAdapter
	version string
	times   map[string]time.Time
	err     error
	sawCred *registry.Credential
	calls   int
}

func (a *releaseTimeAdapter) ReleaseTimeAuthority() registry.TimeAuthority {
	return registry.TimeByPublisher
}

func (a *releaseTimeAdapter) ReleaseVersion(registry.Artifact) (string, bool) {
	return a.version, a.version != ""
}

func (a *releaseTimeAdapter) ReleaseTimes(_ context.Context, _ registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	a.calls++
	a.sawCred = cred
	return a.times, a.err
}

// capturingAgeChecker hands the ReleaseTimer it was given back to the test.
type capturingAgeChecker struct{ timer ReleaseTimer }

func (c *capturingAgeChecker) CheckAge(_ context.Context, _ auth.Principal, _ registry.Artifact, rt ReleaseTimer) (AgeVerdict, error) {
	c.timer = rt
	return AgeVerdict{}, nil
}

func TestGatewayAge_ReleaseTimer_UsesTheRequestsAdapter(t *testing.T) {
	released := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	adapter := &releaseTimeAdapter{
		fakeAdapter: &fakeAdapter{name: "npm", body: "x"},
		version:     "1.0.0",
		times:       map[string]time.Time{"1.0.0": released},
	}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	capture := &capturingAgeChecker{}
	gw.Age = capture

	if err := gw.checkAge(context.Background(), principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if v, ok := capture.timer.Version(); !ok || v != "1.0.0" {
		t.Fatalf("Version() = %q, %v", v, ok)
	}
	got, err := capture.timer.ReleaseTimes(context.Background())
	if err != nil || !got["1.0.0"].Equal(released) {
		t.Fatalf("ReleaseTimes() = %v, %v", got, err)
	}
	if adapter.calls != 1 {
		t.Fatalf("adapter asked %d times, want 1", adapter.calls)
	}
}

func TestGatewayAge_ReleaseTimer_ReportsAuthority(t *testing.T) {
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "go", body: "x"}, version: "1.0.0"}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	capture := &capturingAgeChecker{}
	gw.Age = capture
	if err := gw.checkAge(context.Background(), principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if got := capture.timer.Authority(); got != registry.TimeByPublisher {
		t.Fatalf("Authority() = %v, want the adapter's declaration", got)
	}

	plain := &fakeAdapter{name: "npm", body: "x"}
	if err := gw.checkAge(context.Background(), principal, art, plain); err != nil {
		t.Fatal(err)
	}
	if got := capture.timer.Authority(); !got.Asserted() {
		t.Fatalf("Authority() of an adapter with no release times = %v, want the stricter unspecified class", got)
	}
}

func TestGatewayAge_ReleaseTimer_AdapterWithoutReleaseTimesIsNotCovered(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "x"}
	gw, principal, art := ageGateway(adapter, memstore.New())
	capture := &capturingAgeChecker{}
	gw.Age = capture

	if err := gw.checkAge(context.Background(), principal, art, adapter); err != nil {
		t.Fatal(err)
	}
	if _, ok := capture.timer.Version(); ok {
		t.Fatal("an adapter with no release times must not be covered")
	}
	if _, err := capture.timer.ReleaseTimes(context.Background()); err == nil {
		t.Fatal("ReleaseTimes must fail for an adapter that cannot answer")
	}
}

func TestGatewayAge_ReleaseTimer_PropagatesUpstreamError(t *testing.T) {
	adapter := &releaseTimeAdapter{fakeAdapter: &fakeAdapter{name: "npm", body: "x"}, version: "1.0.0", err: errors.New("upstream down")}
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	capture := &capturingAgeChecker{}
	gw.Age = capture
	_ = gw.checkAge(context.Background(), principal, art, adapter)
	if _, err := capture.timer.ReleaseTimes(context.Background()); err == nil {
		t.Fatal("an upstream failure must reach the checker")
	}
}

func ageGateway(adapter *fakeAdapter, store storage.Store) (*Gateway, auth.Principal, registry.Artifact) {
	reg := registry.NewManager()
	reg.Register(adapter)
	gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	return gw, auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "fresh", Version: "1.0.0", Path: "fresh-1.0.0.tgz"}
}

// A blocked miss must never reach upstream or leave bytes in storage.
func TestGatewayFetch_AgeBlocked_NeverCallsUpstream(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "should-never-be-fetched"}
	store := memstore.New()
	gw, principal, art := ageGateway(adapter, store)
	gw.Age = fakeAgeChecker{verdict: AgeVerdict{Blocked: true, Reason: "released 1 day ago; policy requires 7"}}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var blocked *ErrAgeBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("want ErrAgeBlocked, got %v", err)
	}
	if blocked.Verdict.Reason == "" {
		t.Fatal("verdict reason must reach the caller")
	}
	if adapter.calls != 0 {
		t.Fatalf("adapter called %d times, want 0", adapter.calls)
	}
	if exists, _ := store.Exists(context.Background(), storageKey(principal, art)); exists {
		t.Fatal("blocked artifact left in storage")
	}
}

// A threshold raised after caching must stop serving the cached copy.
func TestGatewayFetch_AgeBlocked_BlocksAnAlreadyCachedHit(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "cached-before-policy"}
	gw, principal, art := ageGateway(adapter, memstore.New())

	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter); err != nil {
		t.Fatalf("initial populate: %v", err)
	}
	gw.Age = fakeAgeChecker{verdict: AgeVerdict{Blocked: true, Reason: "too new"}}
	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var blocked *ErrAgeBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("want ErrAgeBlocked on the cached hit, got %v", err)
	}
}

func TestGatewayFetch_AgeBlocked_DirectModeGated(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "should-never-be-fetched"}
	gw, principal, art := ageGateway(adapter, memstore.New())
	gw.Age = fakeAgeChecker{verdict: AgeVerdict{Blocked: true, Reason: "too new"}}

	_, _, err := gw.fetchMode(context.Background(), principal, art, adapter, FetchModeDirect)
	var blocked *ErrAgeBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("want ErrAgeBlocked from a direct-mode miss, got %v", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("adapter called %d times, want 0", adapter.calls)
	}
}

// A checker that errors fails secure, unlike Blocklist.
func TestGatewayFetch_AgeCheckError_FailsSecure(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "should-never-be-fetched"}
	gw, principal, art := ageGateway(adapter, memstore.New())
	gw.Age = fakeAgeChecker{err: errors.New("settings store down")}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var blocked *ErrAgeBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("want ErrAgeBlocked, got %v", err)
	}
	if adapter.calls != 0 {
		t.Fatalf("adapter called %d times, want 0", adapter.calls)
	}
}

func TestGatewayFetch_AgeAllowed_ServesNormally(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "ok"}
	gw, principal, art := ageGateway(adapter, memstore.New())
	gw.Age = fakeAgeChecker{}

	rc, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	if err != nil {
		t.Fatalf("allowed artifact failed: %v", err)
	}
	_ = rc.Close()
}
