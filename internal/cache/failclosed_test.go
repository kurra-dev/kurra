package cache

import (
	"context"
	"errors"
	"testing"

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
