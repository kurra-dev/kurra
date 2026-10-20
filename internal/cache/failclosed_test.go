package cache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type erroringChecker struct{}

func (erroringChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{}, errors.New("governance store unavailable")
}

type failClosedSettings struct{ on bool }

func (s failClosedSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	if s.on {
		return map[string]any{"governance_fail_closed": true}, nil
	}
	return map[string]any{}, nil
}

// With governance_fail_closed set, a blocklist that cannot answer refuses the
// request instead of letting it through, on every way an artifact is served.
func TestBlocklistLookupError_FailsClosedWhenTheTenantAsks(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode FetchMode
		warm bool
	}{
		{"cold, cache first", FetchModeCacheFirst, false},
		{"cold, direct", FetchModeDirect, false},
		{"already cached", FetchModeCacheFirst, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := &fakeAdapter{name: "npm", body: "bytes"}
			gw := robustnessGateway(t, memstore.New(), adapter)
			if tc.warm {
				if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
					t.Fatal(err)
				}
			}
			gw.Blocklist = erroringChecker{}
			gw.Settings = failClosedSettings{on: true}
			calls := adapter.calls

			err := fetchFor(gw, robustnessArtifact, adapter, tc.mode)
			if !errors.As(err, new(*ErrBlocklistUnavailable)) {
				t.Fatalf("err = %v, want ErrBlocklistUnavailable", err)
			}
			if adapter.calls != calls {
				t.Fatal("the upstream was contacted although the governance check could not run")
			}
		})
	}
}

// Without the setting the lookup's failure still lets the request through, as
// before: an outage of the governance store is not an outage of the registry.
func TestBlocklistLookupError_FailsOpenByDefault(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	gw.Blocklist = erroringChecker{}
	gw.Settings = failClosedSettings{on: false}
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
}

// lastKnownResolver reads settings until it is switched to failing, and then
// can still say what it last read, like tenancy.CachedEffectiveSettings.
type lastKnownResolver struct {
	settings map[string]any
	fail     *atomic.Bool
	forgot   bool
}

func (r lastKnownResolver) EffectiveSettings(context.Context, string) (map[string]any, error) {
	if r.fail.Load() {
		return nil, errors.New("settings unavailable")
	}
	return r.settings, nil
}

func (r lastKnownResolver) LastKnown(string) (map[string]any, bool) {
	return r.settings, !r.forgot
}

// The posture holds when the settings read fails too, which is what an outage
// of the shared database does.
func TestBlocklistLookupError_PostureSurvivesAFailingSettingsRead(t *testing.T) {
	var fail atomic.Bool
	gw := robustnessGateway(t, memstore.New(), &fakeAdapter{name: "npm"})
	gw.Blocklist = erroringChecker{}

	gw.Settings = lastKnownResolver{settings: map[string]any{"governance_fail_closed": true}, fail: &fail}
	fail.Store(true)
	if err := gw.CheckBlocklist(context.Background(), robustnessPrincipal, robustnessArtifact); !errors.As(err, new(*ErrBlocklistUnavailable)) {
		t.Fatalf("err = %v, want ErrBlocklistUnavailable from the last known setting", err)
	}

	gw.Settings = lastKnownResolver{settings: map[string]any{"governance_fail_closed": true}, fail: &fail, forgot: true}
	if err := gw.CheckBlocklist(context.Background(), robustnessPrincipal, robustnessArtifact); err != nil {
		t.Fatalf("err = %v, want a tenant that was never read to fail open", err)
	}

	gw.Settings = lastKnownResolver{settings: map[string]any{}, fail: &fail}
	if err := gw.CheckBlocklist(context.Background(), robustnessPrincipal, robustnessArtifact); err != nil {
		t.Fatalf("err = %v, want a tenant that left it off to fail open", err)
	}
}

// An allow the cache held before the lookup began failing is not an answer:
// the tenant's posture applies. A block it held is still enforced.
func TestBlocklistLookupError_StaleAllowDoesNotMaskAnOutage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verdict  policy.Verdict
		failOpen bool
		want     func(error) bool
	}{
		{"fail-closed tenant, stale allow", policy.Verdict{Decision: policy.Allow}, false, func(err error) bool { return errors.As(err, new(*ErrBlocklistUnavailable)) }},
		{"default tenant, stale allow", policy.Verdict{Decision: policy.Allow}, true, func(err error) bool { return err == nil }},
		{"fail-closed tenant, stale block", policy.Verdict{Decision: policy.Block}, false, func(err error) bool { return errors.As(err, new(*ErrArtifactBlocked)) }},
		{"default tenant, stale block", policy.Verdict{Decision: policy.Block}, true, func(err error) bool { return errors.As(err, new(*ErrArtifactBlocked)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inner := &flakyChecker{verdict: tc.verdict}
			cached := NewCachedBlocklistChecker(inner)
			gw := robustnessGateway(t, memstore.New(), &fakeAdapter{name: "npm"})
			gw.Blocklist, gw.Settings = cached, failClosedSettings{on: !tc.failOpen}
			if err := gw.CheckBlocklist(context.Background(), robustnessPrincipal, robustnessArtifact); (tc.verdict.Decision == policy.Block) != (err != nil) {
				t.Fatalf("priming check: %v", err)
			}
			cached.entries.Update(blocklistCacheKey(robustnessPrincipal.TenantID, robustnessArtifact), func(e blocklistCacheEntry, _ bool) (blocklistCacheEntry, bool) {
				e.expiresAt = time.Now().Add(-time.Minute)
				return e, true
			})
			inner.fail = true

			if err := gw.CheckBlocklist(context.Background(), robustnessPrincipal, robustnessArtifact); !tc.want(err) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// An unreadable settings lookup does not turn a blocklist hiccup into a refusal.
func TestBlocklistLookupError_UnreadableSettingsFailOpen(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := robustnessGateway(t, memstore.New(), adapter)
	gw.Blocklist = erroringChecker{}
	gw.Settings = fakeSettingsResolver{err: errors.New("settings unavailable")}
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
}
