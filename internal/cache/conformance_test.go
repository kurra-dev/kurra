package cache

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// The name-keyed gates must refuse on every way a cached or fetched artifact
// can reach a client, not only on the path each was first written for. Each
// gate is switched on after the artifact may already be stored, which is how a
// tightened policy meets an object cached under the old one.
type toggledGate struct {
	name    string
	install func(gw *Gateway, on *atomic.Bool)
	refused func(error) bool
}

type toggledChecker struct{ on *atomic.Bool }

func (c toggledChecker) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	if c.on.Load() {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"switched on"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// toggledAge blocks only where the real checker can: it needs the adapter's
// release times.
type toggledAge struct{ on *atomic.Bool }

func (c toggledAge) CheckAge(_ context.Context, _ auth.Principal, _ registry.Artifact, times ReleaseTimer) (AgeVerdict, error) {
	return AgeVerdict{Blocked: c.on.Load() && times.Covered(), Reason: "switched on"}, nil
}

// releaseTimed makes an adapter state release times, so the age gate covers it.
type releaseTimed struct{ registry.Adapter }

func (releaseTimed) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }

func (releaseTimed) ReleaseVersion(a registry.Artifact) (string, bool) { return a.Version, true }

func (releaseTimed) ReleaseTimes(context.Context, registry.Artifact, *registry.Credential) (map[string]time.Time, error) {
	return map[string]time.Time{}, nil
}

// timedHead is a releaseTimed adapter that answers HEAD and counts the
// requests.
type timedHead struct {
	releaseTimed
	heads atomic.Int32
}

func (h *timedHead) Head(context.Context, registry.Artifact, *registry.Credential) (registry.Head, error) {
	h.heads.Add(1)
	return registry.Head{ContentLength: 5}, nil
}

// toggledSettings disables the npm ecosystem while on.
type toggledSettings struct{ on *atomic.Bool }

func (s toggledSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	if s.on.Load() {
		return map[string]any{"disabled_ecosystems": []any{"npm"}}, nil
	}
	return map[string]any{}, nil
}

func nameGates() []toggledGate {
	return []toggledGate{
		{
			name:    "ecosystem disabled",
			install: func(gw *Gateway, on *atomic.Bool) { gw.Settings = toggledSettings{on} },
			refused: func(err error) bool { return errors.As(err, new(*ErrEcosystemDisabled)) },
		},
		{
			name:    "reputation",
			install: func(gw *Gateway, on *atomic.Bool) { gw.Reputation = toggledChecker{on} },
			refused: func(err error) bool { return errors.As(err, new(*ErrReputationBlocked)) },
		},
		{
			name:    "blocklist",
			install: func(gw *Gateway, on *atomic.Bool) { gw.Blocklist = toggledChecker{on} },
			refused: func(err error) bool { return errors.As(err, new(*ErrArtifactBlocked)) },
		},
		{
			name:    "age",
			install: func(gw *Gateway, on *atomic.Bool) { gw.Age = toggledAge{on} },
			refused: func(err error) bool { return errors.As(err, new(*ErrAgeBlocked)) },
		},
	}
}

// statHitFor is the HEAD path.
func statHitFor(gw *Gateway, art registry.Artifact, adapter registry.Adapter) error {
	_, _, err := gw.StatHit(context.Background(), robustnessPrincipal, art, adapter)
	return err
}

func fetchFor(gw *Gateway, art registry.Artifact, adapter registry.Adapter, mode FetchMode) error {
	rc, _, err := gw.fetchMode(context.Background(), robustnessPrincipal, art, adapter, mode)
	if err == nil {
		_, _ = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	return err
}

// A package document is refused for a disabled ecosystem just as a file is.
func TestEcosystemDisabled_RefusesPackageDocuments(t *testing.T) {
	var on atomic.Bool
	adapter := &digestAdapter{fakeAdapter: fakeAdapter{name: "npm"}, metadata: "doc"}
	gw, _ := digestGateway(t, adapter)
	gw.Settings = toggledSettings{&on}
	meta := registry.Artifact{Ecosystem: "npm", Name: "left-pad"}

	if _, err := gw.FetchMetadataLiveStale(context.Background(), robustnessPrincipal, meta, adapter); err != nil {
		t.Fatalf("enabled: %v", err)
	}
	on.Store(true)
	before := adapter.metaCalls
	_, err := gw.FetchMetadataLiveStale(context.Background(), robustnessPrincipal, meta, adapter)
	if !errors.As(err, new(*ErrEcosystemDisabled)) || adapter.metaCalls != before {
		t.Fatalf("disabled: err = %v, upstream calls = %d, want a refusal without contacting the upstream", err, adapter.metaCalls-before)
	}
}

func TestNameGates_RefuseOnEveryPath(t *testing.T) {
	for _, gate := range nameGates() {
		t.Run(gate.name, func(t *testing.T) {
			for _, mode := range []struct {
				name string
				mode FetchMode
			}{{"cache_first", FetchModeCacheFirst}, {"direct", FetchModeDirect}} {
				t.Run(mode.name+"/cold", func(t *testing.T) {
					var on atomic.Bool
					fake := &fakeAdapter{name: "npm", body: "bytes"}
					adapter := releaseTimed{fake}
					gw := robustnessGateway(t, memstore.New(), adapter)
					gate.install(gw, &on)
					on.Store(true)
					if err := fetchFor(gw, robustnessArtifact, adapter, mode.mode); !gate.refused(err) {
						t.Fatalf("err = %v, want a %s refusal", err, gate.name)
					}
					if fake.calls != 0 {
						t.Fatal("the upstream was contacted for a refused artifact")
					}
				})

				t.Run(mode.name+"/already cached", func(t *testing.T) {
					var on atomic.Bool
					adapter := releaseTimed{&fakeAdapter{name: "npm", body: "bytes"}}
					gw := robustnessGateway(t, memstore.New(), adapter)
					gate.install(gw, &on)
					if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
						t.Fatalf("priming fetch: %v", err)
					}
					on.Store(true)
					if err := fetchFor(gw, robustnessArtifact, adapter, mode.mode); !gate.refused(err) {
						t.Fatalf("err = %v, want a %s refusal of the cached copy", err, gate.name)
					}
				})
			}

			t.Run("HEAD of a cached artifact", func(t *testing.T) {
				var on atomic.Bool
				adapter := releaseTimed{&fakeAdapter{name: "npm", body: "bytes"}}
				gw := robustnessGateway(t, memstore.New(), adapter)
				gate.install(gw, &on)
				if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
					t.Fatalf("priming fetch: %v", err)
				}
				on.Store(true)
				if err := statHitFor(gw, robustnessArtifact, adapter); !gate.refused(err) {
					t.Fatalf("err = %v, want a %s refusal", err, gate.name)
				}
			})

			t.Run("HEAD of an uncached artifact", func(t *testing.T) {
				var on atomic.Bool
				adapter := &timedHead{releaseTimed: releaseTimed{&fakeAdapter{name: "npm", body: "bytes"}}}
				gw := robustnessGateway(t, memstore.New(), adapter)
				gate.install(gw, &on)
				on.Store(true)
				if _, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, robustnessArtifact, adapter); !gate.refused(err) {
					t.Fatalf("err = %v, want a %s refusal", err, gate.name)
				}
				if adapter.heads.Load() != 0 {
					t.Fatal("the upstream was asked about a refused artifact")
				}
			})

			t.Run("request that waited on another request's fetch", func(t *testing.T) {
				var on atomic.Bool
				blocking := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
				adapter := releaseTimed{blocking}
				gw := robustnessGateway(t, memstore.New(), adapter)
				gate.install(gw, &on)

				leader := make(chan error, 1)
				go func() { leader <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
				for blocking.calls.Load() == 0 {
					time.Sleep(time.Millisecond)
				}
				// The leader is past the gates; the policy tightens now.
				on.Store(true)
				follower := make(chan error, 1)
				go func() { follower <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
				time.Sleep(50 * time.Millisecond)
				close(blocking.release)

				<-leader
				select {
				case err := <-follower:
					if !gate.refused(err) {
						t.Fatalf("err = %v, want the waiter to be refused by %s", err, gate.name)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("the waiter never returned")
				}
			})
		})
	}
}
