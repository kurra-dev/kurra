package tenancy

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/policy"
)

func TestFloorsOf_ModeIsForbidUnlessExplicitlyAllow(t *testing.T) {
	for name, org := range map[string]map[string]any{
		"nil":      nil,
		"unset":    {},
		"garbage":  {FloorExceptionsKey: "sometimes"},
		"wrong":    {FloorExceptionsKey: true},
		"approval": {FloorExceptionsKey: "require_org_approval"},
		"forbid":   {FloorExceptionsKey: "forbid"},
	} {
		if got := FloorsOf(org).Mode; got != FloorExceptionsForbid {
			t.Errorf("%s: mode %q, want forbid", name, got)
		}
	}
	if got := FloorsOf(map[string]any{FloorExceptionsKey: "allow"}).Mode; got != FloorExceptionsAllow {
		t.Errorf("allow: mode %q", got)
	}
}

func TestFloors_Engaged(t *testing.T) {
	cases := []struct {
		name      string
		org       map[string]any
		ecosystem string
		want      []string
	}{
		{"nothing set", nil, "npm", nil},
		{"base min age", map[string]any{MinAgeDaysKey: 7.0}, "npm", []string{policy.GateMinAge}},
		{"min age for another ecosystem", map[string]any{MinAgeOverridesKey: map[string]any{"pypi": 3.0}}, "npm", nil},
		{"min age override", map[string]any{MinAgeOverridesKey: map[string]any{"npm": 3.0}}, "npm", []string{policy.GateMinAge}},
		{"zero min age", map[string]any{MinAgeDaysKey: 0.0}, "npm", nil},
		{"signature warn", map[string]any{SignaturePolicyKey: "warn"}, "npm", nil},
		{"signature require", map[string]any{SignaturePolicyKey: "require"}, "npm", []string{policy.GateSignature}},
		{"signature override", map[string]any{SignaturePolicyOverridesKey: map[string]any{"npm": "require"}}, "npm", []string{policy.GateSignature}},
		{"signature override elsewhere", map[string]any{SignaturePolicyOverridesKey: map[string]any{"pypi": "require"}}, "npm", nil},
		{"attestation require", map[string]any{AttestationPolicyKey: "require"}, "pypi", []string{policy.GateAttestation}},
		{"advisory by severity", map[string]any{AdvisoryBlockSeverityKey: "high"}, "npm", []string{policy.GateAdvisory, policy.GateAdvisoryUnavailable}},
		{"advisory by enabled alone", map[string]any{"advisory_block_enabled": true}, "npm", []string{policy.GateAdvisory, policy.GateAdvisoryUnavailable}},
		{"advisory disabled", map[string]any{"advisory_block_enabled": false}, "npm", nil},
		{"advisory invalid severity", map[string]any{AdvisoryBlockSeverityKey: "info"}, "npm", nil},
		{"all", map[string]any{MinAgeDaysKey: 1.0, SignaturePolicyKey: "require", AttestationPolicyKey: "require", AdvisoryBlockSeverityKey: "low"}, "npm",
			[]string{policy.GateMinAge, policy.GateSignature, policy.GateAttestation, policy.GateAdvisory, policy.GateAdvisoryUnavailable}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FloorsOf(tc.org).Engaged(tc.ecosystem); !slices.Equal(got, tc.want) {
				t.Errorf("Engaged = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFloors_Barred(t *testing.T) {
	org := map[string]any{MinAgeDaysKey: 7.0}
	if got := FloorsOf(org).Barred("npm"); !slices.Equal(got, []string{policy.GateMinAge}) {
		t.Errorf("forbid: Barred = %v", got)
	}
	org[FloorExceptionsKey] = FloorExceptionsAllow
	if got := FloorsOf(org).Barred("npm"); got != nil {
		t.Errorf("allow: Barred = %v, want none", got)
	}
}

// With nothing known about the organization the mode is forbid and no gate is
// engaged, so nothing is barred and nothing is allowed by an explicit switch.
func TestFloorsOf_NilIsForbid(t *testing.T) {
	f := FloorsOf(nil)
	if f.Mode != FloorExceptionsForbid || len(f.Engaged("npm")) != 0 || len(f.Barred("npm")) != 0 {
		t.Fatalf("FloorsOf(nil) = %+v", f)
	}
}

func TestCachedEffectiveSettings_FloorsFollowTheOrganizationOnly(t *testing.T) {
	stores := &liveStores{
		// A tenant cannot grant itself the switch or make its own floor the organization's.
		tenant: map[string]any{FloorExceptionsKey: "allow", MinAgeDaysKey: 30.0},
		orgSet: map[string]any{MinAgeDaysKey: 7.0},
	}
	cache := newLiveCache(stores)
	ctx := context.Background()

	f, err := cache.Floors(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if f.Mode != FloorExceptionsForbid || !slices.Equal(f.Barred("npm"), []string{policy.GateMinAge}) {
		t.Fatalf("Floors = %+v", f)
	}
	if eff, _ := cache.EffectiveSettings(ctx, "t1"); eff[FloorExceptionsKey] != nil {
		t.Fatalf("a tenant's floor_exceptions reached the effective settings: %v", eff)
	}

	// A flip is seen after the organization's settings are invalidated, not before.
	stores.set(nil, map[string]any{MinAgeDaysKey: 7.0, FloorExceptionsKey: "allow"})
	if f, _ = cache.Floors(ctx, "t1"); f.Mode != FloorExceptionsForbid {
		t.Fatalf("a cached lookup saw the write before it was invalidated: %+v", f)
	}
	cache.InvalidateAll()
	if f, _ = cache.Floors(ctx, "t1"); f.Mode != FloorExceptionsAllow || len(f.Barred("npm")) != 0 {
		t.Fatalf("after InvalidateAll: %+v", f)
	}
}

type failingTenants struct {
	Store
	fail *bool
	s    *liveStores
}

func (f failingTenants) GetTenant(ctx context.Context, id string) (Tenant, error) {
	if *f.fail {
		return Tenant{}, errors.New("settings store down")
	}
	return liveTenants{s: f.s}.GetTenant(ctx, id)
}

// A lookup that fails after the entry expired is an error, never the last value
// read: a stale "allow" would be looser than what the organization has set.
func TestCachedEffectiveSettings_FloorsAreNeverServedStale(t *testing.T) {
	stores := &liveStores{orgSet: map[string]any{FloorExceptionsKey: "allow"}}
	fail := false
	cache := NewCachedEffectiveSettings(failingTenants{s: stores, fail: &fail}, liveOrgs{s: stores})
	ctx := context.Background()

	if f, err := cache.Floors(ctx, "t1"); err != nil || f.Mode != FloorExceptionsAllow {
		t.Fatalf("Floors = %+v, %v", f, err)
	}
	cache.mu.Lock()
	e := cache.entries["t1"]
	e.expiresAt = time.Now().Add(-time.Minute)
	cache.entries["t1"] = e
	cache.mu.Unlock()

	fail = true
	if f, err := cache.Floors(ctx, "t1"); err == nil {
		t.Fatalf("Floors after a failed lookup = %+v, want an error", f)
	}
}
